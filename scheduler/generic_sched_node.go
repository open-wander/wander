// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"github.com/open-wander/wander/nomad/structs"
)

// perNodeFits reports whether a system job's group fits a node, by the same
// selection a placement there makes. A node it does not fit goes into filtered.
func (s *GenericScheduler) perNodeFits(tg *structs.TaskGroup, node *structs.Node, filtered map[string]*structs.AllocMetric) bool {
	s.stack.SetNodes([]*structs.Node{node})
	option := s.stack.Select(tg, &SelectOptions{AllocName: structs.AllocName(s.job.Name, tg.Name, 0)})
	if option != nil || s.ctx.Metrics().NodesFiltered == 0 {
		return true
	}
	filtered[tg.Name] = mergeNodeFiltered(filtered[tg.Name], s.ctx.Metrics())
	return false
}

// reportFilteredPerNode reports a group as failed when every node it was to be
// placed on filtered it out, whether before reconciling or at placement.
func (s *GenericScheduler) reportFilteredPerNode(filtered map[string]*structs.AllocMetric) {
	for name, metric := range filtered {
		if s.queuedAllocs[name] > 0 {
			continue
		}
		if s.failedTGAllocs == nil {
			s.failedTGAllocs = make(map[string]*structs.AllocMetric)
		}
		s.failedTGAllocs[name] = metric
	}
}

// computePlacementsPerNode places the allocations of a system or sysbatch job,
// each on its own node. A destructive update's stop is kept when its
// replacement does not fit, so a node that no longer meets the job's
// constraints loses the allocation.
func (s *GenericScheduler) computePlacementsPerNode(destructive, place []placementResult, filtered map[string]*structs.AllocMetric) error {
	nodeByID := make(map[string]*structs.Node, len(s.nodes))
	for _, node := range s.nodes {
		nodeByID[node.ID] = node
	}

	var deploymentID string
	if s.deployment != nil && s.deployment.Active() {
		deploymentID = s.deployment.ID
	}

	// Stop every allocation being replaced before placing any replacement, so
	// a replacement can use the resources and ports that another group's old
	// allocation frees up on the same node.
	for _, missing := range destructive {
		if stop, desc := missing.StopPreviousAlloc(); stop {
			s.plan.AppendStoppedAlloc(missing.PreviousAllocation(), desc, "", "")
		}
	}

	nodes := make([]*structs.Node, 1)
	for _, results := range [][]placementResult{destructive, place} {
		for _, missing := range results {
			tg := missing.TaskGroup()
			prev := missing.PreviousAllocation()
			stopPrevAlloc, _ := missing.StopPreviousAlloc()

			nodeID := perNodeTarget(missing)
			node, ok := nodeByID[nodeID]
			if !ok {
				s.logger.Debug("could not find node", "node_id", nodeID)
				continue
			}

			// A non-canary replacement made while canaries wait gets the
			// latest promoted version, found as a service job's is, and joins
			// that version's deployment. Without one it gets the current job.
			allocDeploymentID := deploymentID
			var downgraded *structs.Job
			if missing.DowngradeNonCanary() {
				id, job, err := s.downgradedJobForPlacement(missing)
				if err != nil {
					return err
				}
				if job != nil && job.Version >= missing.MinJobVersion() && job.LookupTaskGroup(tg.Name) != nil {
					tg, downgraded, allocDeploymentID = job.LookupTaskGroup(tg.Name), job, id
					if err := s.setJob(downgraded); err != nil {
						return err
					}
				}
			}

			// Update the set of placement nodes
			nodes[0] = node
			s.stack.SetNodes(nodes)

			// Attempt to match the task group
			option := s.stack.Select(tg, &SelectOptions{AllocName: missing.Name()})
			if downgraded != nil {
				if err := s.setJob(s.job); err != nil {
					return err
				}
			}

			if option == nil {
				// If this node was filtered because of constraint mismatches
				// and we couldn't create an allocation then decrement
				// queuedAllocs for that task group.
				if s.ctx.Metrics().NodesFiltered > 0 {
					s.queuedAllocs[tg.Name]--
					filtered[tg.Name] = mergeNodeFiltered(filtered[tg.Name], s.ctx.Metrics())

					// A filtered placement is not made, so it no longer counts
					// as one in the plan's annotations. A replacement was
					// counted as a destructive update instead.
					if s.eval.AnnotatePlan && s.plan.Annotations != nil &&
						s.plan.Annotations.DesiredTGUpdates != nil {
						desired := s.plan.Annotations.DesiredTGUpdates[tg.Name]
						switch {
						case missing.Canary():
							desired.Canary -= 1
						case !stopPrevAlloc:
							desired.Place -= 1
						}
					}

					// Filtered nodes are not reported to users, just omitted
					// from the job status
					continue
				}

				// Check if this task group has already failed, reported to the
				// user as a count
				if metric, ok := s.failedTGAllocs[tg.Name]; ok {
					metric.CoalescedFailures += 1
					metric.ExhaustResources(tg)
					continue
				}

				// Store the available nodes by datacenter
				s.ctx.Metrics().NodesAvailable = s.nodesByDC
				s.ctx.Metrics().NodesInPool = len(s.nodes)

				// Compute top K scoring node metadata
				s.ctx.Metrics().PopulateScoreMetaData()

				// Lazy initialize the failed map
				if s.failedTGAllocs == nil {
					s.failedTGAllocs = make(map[string]*structs.AllocMetric)
				}

				// Update metrics with the resources requested by the task group.
				s.ctx.Metrics().ExhaustResources(tg)

				// Actual failure to start this task on this candidate node,
				// report it individually
				s.failedTGAllocs[tg.Name] = s.ctx.Metrics()
				_ = s.addBlocked(node)

				continue
			}

			// Store the available nodes by datacenter
			s.ctx.Metrics().NodesAvailable = s.nodesByDC
			s.ctx.Metrics().NodesInPool = len(s.nodes)

			// Compute top K scoring node metadata
			s.ctx.Metrics().PopulateScoreMetaData()

			// Create an allocation for this
			alloc := s.newPlacedAlloc(option, tg, missing.Name())
			alloc.DeploymentID = allocDeploymentID
			if missing.Canary() && deploymentID != "" {
				alloc.DeploymentStatus = &structs.AllocDeploymentStatus{Canary: true}
			}

			// If the new allocation is replacing an older allocation then we
			// record the older allocation id so that they are chained
			if prev != nil {
				alloc.PreviousAllocation = prev.ID
			}

			s.handlePreemptions(option, alloc, missing)

			s.plan.AppendAlloc(alloc, downgraded)
		}
	}

	return nil
}

// perNodeTarget returns the node a per-node placement must go on. A new
// placement names it, and a destructive update's replacement goes where the
// allocation it replaces ran.
func perNodeTarget(p placementResult) string {
	if place, ok := p.(allocPlaceResult); ok {
		return place.nodeID
	}
	return p.PreviousAllocation().NodeID
}

func mergeNodeFiltered(acc, curr *structs.AllocMetric) *structs.AllocMetric {
	if acc == nil {
		return curr.Copy()
	}

	acc.NodesEvaluated += curr.NodesEvaluated
	acc.NodesFiltered += curr.NodesFiltered

	if acc.ClassFiltered == nil {
		acc.ClassFiltered = make(map[string]int)
	}
	for k, v := range curr.ClassFiltered {
		acc.ClassFiltered[k] += v
	}
	if acc.ConstraintFiltered == nil {
		acc.ConstraintFiltered = make(map[string]int)
	}
	for k, v := range curr.ConstraintFiltered {
		acc.ConstraintFiltered[k] += v
	}
	acc.AllocationTime += curr.AllocationTime
	return acc
}

// addBlocked creates a new blocked eval for this job on this node
// and submit to the planner (worker.go), which keeps the eval for execution later
func (s *GenericScheduler) addBlocked(node *structs.Node) error {
	e := s.ctx.Eligibility()
	escaped := e.HasEscaped()

	// Only store the eligible classes if the eval hasn't escaped.
	var classEligibility map[string]bool
	if !escaped {
		classEligibility = e.GetClasses()
	}

	blocked := s.eval.CreateBlockedEval(classEligibility, escaped, e.QuotaLimitReached(), s.failedTGAllocs)
	blocked.StatusDescription = blockedEvalFailedPlacements
	blocked.NodeID = node.ID

	return s.planner.CreateEval(blocked)
}
