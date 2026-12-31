// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"github.com/open-wander/wander/nomad/structs"
)

// computePlacementsPerNode places the allocations of a system or sysbatch job,
// each on its own node. A destructive update's stop is kept when its
// replacement does not fit, so a node that no longer meets the job's
// constraints loses the allocation.
func (s *GenericScheduler) computePlacementsPerNode(destructive, place []placementResult) error {
	nodeByID := make(map[string]*structs.Node, len(s.nodes))
	for _, node := range s.nodes {
		nodeByID[node.ID] = node
	}

	// Track node filtering, to only report an error if all nodes have been
	// filtered.
	var filteredMetrics map[string]*structs.AllocMetric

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

			// Update the set of placement nodes
			nodes[0] = node
			s.stack.SetNodes(nodes)

			// Attempt to match the task group
			option := s.stack.Select(tg, &SelectOptions{AllocName: missing.Name()})

			if option == nil {
				// If this node was filtered because of constraint mismatches
				// and we couldn't create an allocation then decrement
				// queuedAllocs for that task group.
				if s.ctx.Metrics().NodesFiltered > 0 {
					queued := s.queuedAllocs[tg.Name] - 1
					s.queuedAllocs[tg.Name] = queued

					if filteredMetrics == nil {
						filteredMetrics = map[string]*structs.AllocMetric{}
					}
					filteredMetrics[tg.Name] = mergeNodeFiltered(filteredMetrics[tg.Name], s.ctx.Metrics())

					if queued <= 0 {
						if s.failedTGAllocs == nil {
							s.failedTGAllocs = make(map[string]*structs.AllocMetric)
						}
						s.failedTGAllocs[tg.Name] = filteredMetrics[tg.Name]
					}

					// A filtered placement is not made, so it no longer counts
					// as one in the plan's annotations. A replacement was
					// counted as a destructive update instead.
					if !stopPrevAlloc && s.eval.AnnotatePlan && s.plan.Annotations != nil &&
						s.plan.Annotations.DesiredTGUpdates != nil {
						desired := s.plan.Annotations.DesiredTGUpdates[tg.Name]
						desired.Place -= 1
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

			// If the new allocation is replacing an older allocation then we
			// record the older allocation id so that they are chained
			if prev != nil {
				alloc.PreviousAllocation = prev.ID
			}

			s.handlePreemptions(option, alloc, missing)

			s.plan.AppendAlloc(alloc, nil)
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
