// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"math"
	"slices"

	"github.com/open-wander/wander/nomad/structs"
)

// placePerNode switches the reconciler to per-node mode for a system or
// sysbatch job: each group runs its count on every ready node.
func (a *allocReconciler) placePerNode(ready []*structs.Node, notReady map[string]struct{}) {
	a.perNode = true
	a.readyNodes = ready
	a.notReadyNodes = notReady
}

// computePerNode reconciles every group of a system or sysbatch job. These
// jobs have no deployments, canaries or rescheduling.
func (a *allocReconciler) computePerNode(m allocMatrix) {
	// The job's update block limits destructive updates across all groups.
	a.rollingLimit = math.MaxInt
	if !a.job.Stopped() && a.job.Update.Rolling() {
		a.rollingLimit = a.job.Update.MaxParallel
	}

	ready := make(map[string]struct{}, len(a.readyNodes))
	for _, node := range a.readyNodes {
		ready[node.ID] = struct{}{}
	}

	for group, all := range m {
		a.computeGroupPerNode(group, all, ready)
	}
}

// computeGroupPerNode reconciles one group of a system or sysbatch job.
func (a *allocReconciler) computeGroupPerNode(groupName string, all allocSet, ready map[string]struct{}) {
	desiredChanges := new(structs.DesiredUpdates)
	a.result.desiredTGUpdates[groupName] = desiredChanges

	// A stopped job, or one whose group was removed, needs no allocations.
	var tg *structs.TaskGroup
	if !a.job.Stopped() {
		tg = a.job.LookupTaskGroup(groupName)
	}
	var names []string
	if tg != nil {
		names = make([]string, tg.Count)
		for i := range names {
			names[i] = structs.AllocName(a.job.Name, tg.Name, uint(i))
		}
	}

	stop := func(alloc *structs.Allocation) {
		a.result.stop = append(a.result.stop, allocStopResult{
			alloc:             alloc,
			statusDescription: allocNotNeeded,
		})
		desiredChanges.Stop++
	}

	// A live allocation the job no longer needs is stopped before its node is
	// looked at, so one on a lost node is stopped rather than marked lost. The
	// group's set is only copied when there is something to take out of it,
	// as a job that has not changed is evaluated on every node update.
	notNeeded := make(allocSet)
	for id, alloc := range all {
		if !alloc.TerminalStatus() && !slices.Contains(names, alloc.Name) {
			stop(alloc)
			notNeeded[id] = alloc
		}
	}
	if tg == nil {
		return
	}
	needed := all
	if len(notNeeded) > 0 {
		needed = all.difference(notNeeded)
	}

	// A node already runs a name while any live allocation holds it there,
	// whatever happens to that allocation below.
	type nodeName struct{ node, name string }
	present := make(map[nodeName]struct{}, len(needed))
	for _, alloc := range needed {
		if !alloc.TerminalStatus() {
			present[nodeName{alloc.NodeID, alloc.Name}] = struct{}{}
		}
	}

	untainted, migrate, lost, disconnecting, reconnecting, ignore := needed.filterByTainted(
		a.taintedNodes, a.supportsDisconnectedClients, a.now, true)

	// Allocations on a draining or lost node are stopped, and replaced only
	// once the node is ready again.
	a.markStop(migrate, "", allocNodeTainted)
	desiredChanges.Migrate += uint64(len(migrate))
	a.markStop(lost, structs.AllocClientStatusLost, allocLost)

	// A disconnected node's allocations wait for it as unknown. Nothing is
	// evaluated when the disconnect expires; the next evaluation of the job
	// finds them lost.
	for _, alloc := range disconnecting {
		updated := alloc.Copy()
		updated.ClientStatus = structs.AllocClientStatusUnknown
		updated.AppendState(structs.AllocStateFieldClientStatus, structs.AllocClientStatusUnknown)
		updated.ClientDescription = allocUnknown
		a.result.disconnectUpdates[updated.ID] = updated
	}

	// Finished allocations are looked up by node and name when filling each
	// ready node below.
	finished := make(structs.TerminalByNodeByName)
	for _, alloc := range ignore {
		if alloc.TerminalStatus() {
			finished.Set(alloc)
			continue
		}
		desiredChanges.Ignore++
	}

	var destructive []*structs.Allocation
	for _, alloc := range untainted {
		_, onReady := ready[alloc.NodeID]
		_, onNotReady := a.notReadyNodes[alloc.NodeID]

		switch {
		case onNotReady:
			desiredChanges.Ignore++
		case !onReady:
			stop(alloc)
		case alloc.Job.JobModifyIndex == a.job.JobModifyIndex:
			// Only an allocation from an older version of the job is
			// compared with it.
			desiredChanges.Ignore++
		default:
			ignoreChange, destructiveChange, inplace := a.allocUpdateFn(alloc, a.job, tg)
			switch {
			case ignoreChange:
				desiredChanges.Ignore++
			case destructiveChange:
				destructive = append(destructive, alloc)
			default:
				desiredChanges.InPlaceUpdate++
				a.result.inplaceUpdate = append(a.result.inplaceUpdate, inplace)
			}
		}
	}

	// A reconnecting allocation is counted as an in-place update, and a job
	// change made while it was away is applied now. The reconnect is recorded
	// on whatever goes into the plan, so later evaluations stop treating the
	// allocation as reconnecting.
	for _, alloc := range reconnecting {
		// The job is unchanged, so only the reconnect goes into the plan.
		updated := alloc.Copy()
		updated.AppendState(structs.AllocStateFieldClientStatus, alloc.ClientStatus)
		if alloc.Job.JobModifyIndex == a.job.JobModifyIndex {
			a.result.reconnectUpdates[updated.ID] = updated
			desiredChanges.InPlaceUpdate++
			continue
		}

		// The job changed, so the update carries the reconnect with it.
		ignoreChange, destructiveChange, inplace := a.allocUpdateFn(updated, a.job, tg)
		switch {
		case ignoreChange:
			a.result.reconnectUpdates[updated.ID] = updated
			desiredChanges.Ignore++
		case destructiveChange:
			destructive = append(destructive, updated)
		default:
			desiredChanges.InPlaceUpdate++
			a.result.inplaceUpdate = append(a.result.inplaceUpdate, inplace)
		}
	}

	for _, node := range a.readyNodes {
		for _, name := range names {
			if _, ok := present[nodeName{node.ID, name}]; ok {
				continue
			}

			prev, _ := finished.Get(node.ID, name)
			if prev != nil && a.job.Type == structs.JobTypeSysBatch {
				// A finished sysbatch allocation is not run again unless the
				// job has changed since. A change that could be made in place
				// leaves it as it is, but is still counted as one.
				if prev.Job.JobModifyIndex == a.job.JobModifyIndex {
					desiredChanges.Ignore++
				} else if _, destructiveChange, _ := a.allocUpdateFn(prev, a.job, tg); destructiveChange {
					destructive = append(destructive, prev)
				} else {
					desiredChanges.InPlaceUpdate++
				}
				continue
			}

			a.result.place = append(a.result.place, allocPlaceResult{
				name:          name,
				taskGroup:     tg,
				previousAlloc: prev,
				nodeID:        node.ID,
			})
			desiredChanges.Place++
		}
	}

	// Every destructive update is counted, but max_parallel limits how many
	// this evaluation makes; the rest wait for the next one.
	desiredChanges.DestructiveUpdate += uint64(len(destructive))
	if len(destructive) > a.rollingLimit {
		destructive = destructive[:a.rollingLimit]
		a.result.rollingLimitReached = true
	}
	a.rollingLimit -= len(destructive)

	for _, alloc := range destructive {
		a.result.destructiveUpdate = append(a.result.destructiveUpdate, allocDestructiveResult{
			placeName:             alloc.Name,
			placeTaskGroup:        tg,
			stopAlloc:             alloc,
			stopStatusDescription: allocUpdating,
		})
	}
}
