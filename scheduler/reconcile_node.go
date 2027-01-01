// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"cmp"
	"iter"
	"math"
	"slices"

	"github.com/hashicorp/go-version"
	"github.com/open-wander/wander/nomad/structs"
)

// minWanderVersionSystemDeployments is the first Wander version whose servers
// and clients can follow a system job's deployment.
var minWanderVersionSystemDeployments = version.Must(version.NewVersion("0.4.0"))

// perNodeDeploymentCancelled describes a deployment cancelled because the
// servers or nodes can no longer follow it.
const perNodeDeploymentCancelled = "Cancelled because a server or node runs a Wander version without system job deployments"

// perNodeFitFn reports whether a group fits a node it has no allocation on, by
// the checks a placement there makes. A node without room left still fits.
type perNodeFitFn func(tg *structs.TaskGroup, node *structs.Node) bool

// perNodeSlot is one of a per-node group's names on one ready node; a system
// group has one slot per node. allocFacts is what the current deployment knows
// about the allocation kept in the slot. prev is the finished allocation a
// placement follows, and replace the allocations destructive updates replace:
// usually one, but each of two left with the same name on a node is compared
// alone.
type perNodeSlot struct {
	node       *structs.Node
	name       string
	facts      slotFacts
	allocFacts allocFacts
	prev       *structs.Allocation
	replace    []*structs.Allocation
}

// holdsCompletion reports whether the slot keeps its group's part of the
// deployment from completing: a change is still to make, or its allocation is
// not yet healthy.
func (s *perNodeSlot) holdsCompletion() bool {
	return s.facts.hasAny(factsUnfinished) || s.allocFacts.notHealthy()
}

// perNodeGroup is one group of a per-node job between the passes over it: the
// first keeps its live allocations in their slots and stops the rest, the
// second fills its empty slots, and the third places and replaces from them.
// present holds the node and name of every live allocation, and finished the
// finished allocations a placement may follow. waiting counts allocations left
// unknown on nodes that may still come back.
type perNodeGroup struct {
	tg             *structs.TaskGroup
	desiredChanges *structs.DesiredUpdates
	needed         allocSet
	slots          []*perNodeSlot
	present        map[slotKey]struct{}
	finished       structs.TerminalByNodeByName
	waiting        int
}

// slotKey names a slot: one of a group's names on one node.
type slotKey struct{ node, name string }

// perNodeStopFn puts the reconciler's stops into the scheduler's plan before
// any group is checked against a node, so allocations on their way out count
// against no node's constraints.
type perNodeStopFn func([]allocStopResult)

// allocFacts yields what the current deployment knows about the allocation
// kept in each of the group's slots.
func (g *perNodeGroup) allocFacts() iter.Seq[allocFacts] {
	return func(yield func(allocFacts) bool) {
		for _, slot := range g.slots {
			if !yield(slot.allocFacts) {
				return
			}
		}
	}
}

// desiredTotal is how many allocations the group should run: one for each
// slot that keeps or gets one. An allocation waiting for its node is left out,
// so the progress deadline cannot fail a deployment that is healthy on every
// node it can reach.
func (g *perNodeGroup) desiredTotal() int {
	total := 0
	for _, slot := range g.slots {
		if slot.facts.hasAny(factsCounted) {
			total++
		}
	}
	return total
}

// placePerNode switches the reconciler to per-node mode for a system or
// sysbatch job: each group runs its count on every ready node it fits. fits
// may be nil to try every node, and stopped nil to keep every stop in the
// results. With serversDeploy set, groups with an update strategy roll out
// through a deployment unless a node cannot follow one.
func (a *allocReconciler) placePerNode(ready []*structs.Node, notReady map[string]struct{}, fits perNodeFitFn, stopped perNodeStopFn, serversDeploy bool) {
	a.perNode = true
	a.readyNodes = ready
	a.notReadyNodes = notReady
	a.perNodeFits = fits
	a.perNodeStopped = stopped
	a.perNodeDeployments = serversDeploy
}

// computePerNode reconciles every group of a system or sysbatch job. These
// jobs are never rescheduled to another node.
func (a *allocReconciler) computePerNode(m allocMatrix) {
	var oldClients map[string]struct{}
	if a.perNodeDeployments {
		oldClients = perNodeOldClients(a.readyNodes)
	}
	groups := make([]*perNodeGroup, 0, len(m))
	for name, all := range m {
		groups = append(groups, a.slotsPerNode(name, all, oldClients))
	}

	// Every group's stops are in the plan before any group is checked against
	// a node. A lost allocation would otherwise still hold its distinct
	// property, and keep its replacement off the other nodes that share it.
	if a.perNodeStopped != nil && len(a.result.stop) > 0 {
		a.perNodeStopped(a.result.stop)
		a.result.stop = nil
	}
	for _, g := range groups {
		a.fillPerNode(g)
	}

	// Only a job every server and node can follow rolls out through a deployment.
	for _, g := range groups {
		if slices.ContainsFunc(g.slots, func(slot *perNodeSlot) bool { return slot.facts.tripsGate() }) {
			a.perNodeDeployments = false
		}
	}

	a.computeDeploymentPaused()
	if !a.perNodeDeployments && a.deployment != nil {
		// A node that cannot follow the deployment must not release a rollout
		// the operator holds, or whose canaries wait for promotion. The
		// deployment is kept, so the hold lasts until the operator acts on
		// it, and no destructive update is made until then.
		if a.deploymentPaused || a.deploymentFailed || a.deployment.RequiresPromotion() {
			a.perNodeHeld = a.deployment
		} else if a.deployment.Active() {
			// Allocations placed without the deployment would never count
			// towards it, so its deadline would fail it, and maybe revert
			// the job, while the rollout goes on.
			a.result.deploymentUpdates = append(a.result.deploymentUpdates, &structs.DeploymentStatusUpdate{
				DeploymentID:      a.deployment.ID,
				Status:            structs.DeploymentStatusCancelled,
				StatusDescription: perNodeDeploymentCancelled,
			})
		}
		a.deployment = nil
	}

	// Without deployments, the job's update block limits destructive updates
	// across all groups.
	a.rollingLimit = math.MaxInt
	if !a.perNodeDeployments && !a.job.Stopped() && a.job.Update.Rolling() {
		a.rollingLimit = a.job.Update.MaxParallel
	}

	complete := true
	for _, g := range groups {
		if !a.updatePerNode(g) {
			complete = false
		}
	}

	if a.perNodeDeployments {
		a.computeDeploymentUpdates(complete)
		a.updateDeploymentTotals(groups)
	}
}

// perNodeOldClients returns the nodes whose client runs a Wander version
// without system job deployments, or does not report one. Nodes mostly share a
// few versions, so each is parsed once.
func perNodeOldClients(nodes []*structs.Node) map[string]struct{} {
	minCore := minWanderVersionSystemDeployments.Core()
	meets := make(map[string]bool)
	old := make(map[string]struct{})
	for _, node := range nodes {
		attr := node.Attributes["wander.version"]
		ok, seen := meets[attr]
		if !seen {
			v, err := version.NewVersion(attr)
			ok = err == nil && !v.Core().LessThan(minCore)
			meets[attr] = ok
		}
		if !ok {
			old[node.ID] = struct{}{}
		}
	}
	return old
}

// slotsPerNode makes the changes to one group of a per-node job that do not
// depend on a deployment, and fills in its slots. Allocations the job no longer
// needs, or on draining, lost, disconnected or not ready nodes, get no slot.
func (a *allocReconciler) slotsPerNode(groupName string, all allocSet, oldClients map[string]struct{}) *perNodeGroup {
	g := &perNodeGroup{desiredChanges: new(structs.DesiredUpdates)}
	a.result.desiredTGUpdates[groupName] = g.desiredChanges

	// A stopped job, or one whose group was removed, needs no allocations.
	if !a.job.Stopped() {
		g.tg = a.job.LookupTaskGroup(groupName)
	}
	var names []string
	if g.tg != nil {
		names = make([]string, g.tg.Count)
		for i := range names {
			names[i] = structs.AllocName(a.job.Name, g.tg.Name, uint(i))
		}
	}

	stop := func(alloc *structs.Allocation) {
		a.result.stop = append(a.result.stop, allocStopResult{
			alloc:             alloc,
			statusDescription: allocNotNeeded,
		})
		g.desiredChanges.Stop++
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
	if g.tg == nil {
		return g
	}
	g.needed = all
	if len(notNeeded) > 0 {
		g.needed = all.difference(notNeeded)
	}

	// A node already runs a name while any live allocation holds it there,
	// whatever happens to that allocation below.
	g.present = make(map[slotKey]struct{}, len(g.needed))
	for _, alloc := range g.needed {
		if !alloc.TerminalStatus() {
			g.present[slotKey{alloc.NodeID, alloc.Name}] = struct{}{}
		}
	}

	untainted, migrate, lost, disconnecting, reconnecting, ignore := g.needed.filterByTainted(
		a.taintedNodes, a.supportsDisconnectedClients, a.now, true)

	// Allocations on a draining or lost node are stopped, and replaced only
	// once the node is ready again.
	a.markStop(migrate, "", allocNodeTainted)
	g.desiredChanges.Migrate += uint64(len(migrate))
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
		g.waiting++
	}

	// Finished allocations are looked up by node and name for the empty slots.
	g.finished = make(structs.TerminalByNodeByName)
	for _, alloc := range ignore {
		if alloc.TerminalStatus() {
			g.finished.Set(alloc)
			continue
		}
		if alloc.ClientStatus == structs.AllocClientStatusUnknown {
			g.waiting++
		}
		g.desiredChanges.Ignore++
	}

	// Each of the group's names on each ready node is a slot.
	slots := make(map[slotKey]*perNodeSlot, len(a.readyNodes)*len(names))
	for _, node := range a.readyNodes {
		_, old := oldClients[node.ID]
		for _, name := range names {
			slot := &perNodeSlot{node: node, name: name}
			if old {
				slot.facts |= factOldClient
			}
			slots[slotKey{node.ID, name}] = slot
			g.slots = append(g.slots, slot)
		}
	}

	// A live allocation on a ready node keeps its slot and is checked for job changes.
	for _, alloc := range untainted {
		slot, onReady := slots[slotKey{alloc.NodeID, alloc.Name}]
		_, onNotReady := a.notReadyNodes[alloc.NodeID]
		switch {
		case onNotReady:
			g.desiredChanges.Ignore++
		case !onReady:
			stop(alloc)
		default:
			a.keepSlot(slot, alloc)
			if alloc.Job.JobModifyIndex == a.job.JobModifyIndex || !a.updateSlot(g, slot, alloc) {
				g.desiredChanges.Ignore++
			}
		}
	}

	// A reconnecting allocation keeps its slot, and a job change made while it
	// was away is applied now. The reconnect is recorded on whatever goes into
	// the plan, so later evaluations stop treating the allocation as
	// reconnecting.
	for _, alloc := range reconnecting {
		updated := alloc.Copy()
		updated.AppendState(structs.AllocStateFieldClientStatus, alloc.ClientStatus)

		slot := slots[slotKey{alloc.NodeID, alloc.Name}]
		if slot != nil {
			a.keepSlot(slot, updated)
		}
		switch {
		case alloc.Job.JobModifyIndex == a.job.JobModifyIndex:
			a.result.reconnectUpdates[updated.ID] = updated
			g.desiredChanges.InPlaceUpdate++
		case slot == nil || !a.updateSlot(g, slot, updated):
			// A node that is not ready takes no change yet.
			a.result.reconnectUpdates[updated.ID] = updated
			g.desiredChanges.Ignore++
		}
	}

	return g
}

// fillPerNode fills each of a group's empty slots whose node the group fits.
// A finished sysbatch allocation is not run again unless the job has changed
// since; a change that could be made in place leaves it as it is, but is still
// counted as one.
func (a *allocReconciler) fillPerNode(g *perNodeGroup) {
	if g.tg == nil {
		return
	}
	for _, slot := range g.slots {
		if _, ok := g.present[slotKey{slot.node.ID, slot.name}]; ok {
			continue
		}
		prev, _ := g.finished.Get(slot.node.ID, slot.name)
		if prev != nil && a.job.Type == structs.JobTypeSysBatch {
			if prev.Job.JobModifyIndex == a.job.JobModifyIndex {
				g.desiredChanges.Ignore++
			} else if _, destructiveChange, _ := a.allocUpdateFn(prev, a.job, g.tg); destructiveChange {
				slot.replace = append(slot.replace, prev)
				slot.facts |= factDestructive
			} else {
				g.desiredChanges.InPlaceUpdate++
			}
			continue
		}
		if a.perNodeFits != nil && !a.perNodeFits(g.tg, slot.node) {
			continue
		}
		slot.prev = prev
		slot.facts |= factPlace
	}
}

// keepSlot puts a live allocation in its slot, with what the current
// deployment knows about it.
func (a *allocReconciler) keepSlot(slot *perNodeSlot, alloc *structs.Allocation) {
	slot.facts |= factAlloc
	slot.allocFacts |= a.deploymentFacts(alloc)
}

// updateSlot compares the allocation in a slot with the job's current version
// and returns whether the job changes it. An in-place update goes into the
// plan straight away; a destructive one waits for the second pass.
func (a *allocReconciler) updateSlot(g *perNodeGroup, slot *perNodeSlot, alloc *structs.Allocation) bool {
	ignoreChange, destructiveChange, updated := a.allocUpdateFn(alloc, a.job, g.tg)
	switch {
	case ignoreChange:
		return false
	case destructiveChange:
		slot.replace = append(slot.replace, alloc)
		slot.facts |= factDestructive
	default:
		slot.facts |= factInPlace
		g.desiredChanges.InPlaceUpdate++
		a.result.inplaceUpdate = append(a.result.inplaceUpdate, updated)
	}
	return true
}

// updatePerNode fills a group's empty slots and makes its destructive updates,
// and returns whether its part of the deployment is complete.
func (a *allocReconciler) updatePerNode(g *perNodeGroup) bool {
	if g.tg == nil {
		return true
	}

	var place []*perNodeSlot
	var destructive []*structs.Allocation
	for _, slot := range g.slots {
		switch {
		case slot.facts.has(factPlace):
			place = append(place, slot)
		case slot.facts.has(factDestructive):
			destructive = append(destructive, slot.replace...)
		}
	}

	if a.perNodeDeployments && !g.tg.Update.IsEmpty() {
		return a.rolloutPerNode(g, place, destructive)
	}

	// A held rollout makes no destructive update until the operator acts on
	// its deployment, which evaluates the job again.
	if held := a.perNodeHeld; held != nil {
		dstate := held.TaskGroups[g.tg.Name]
		a.placeSlots(g, place, dstate != nil && dstate.DesiredCanaries > 0 && !dstate.Promoted)
		g.desiredChanges.Ignore += uint64(len(destructive))
		return true
	}
	a.placeSlots(g, place, false)

	// Without a deployment every destructive update is counted, but
	// max_parallel limits how many this evaluation makes; the rest wait for
	// the next one.
	g.desiredChanges.DestructiveUpdate += uint64(len(destructive))
	if len(destructive) > a.rollingLimit {
		destructive = destructive[:a.rollingLimit]
		a.result.rollingLimitReached = true
	}
	a.rollingLimit -= len(destructive)
	a.replacePerNode(g.tg, destructive)
	return true
}

// placeSlots places an allocation in each of the given slots. While the
// group's canaries wait for promotion, one that follows a failed allocation
// outside the canaries gets the latest promoted version, as a service job's
// non-canary replacement does, so a crash does not spread the version under
// test.
func (a *allocReconciler) placeSlots(g *perNodeGroup, slots []*perNodeSlot, canarying bool) {
	for _, slot := range slots {
		p := allocPlaceResult{
			name:          slot.name,
			taskGroup:     g.tg,
			previousAlloc: slot.prev,
			nodeID:        slot.node.ID,
		}
		if canarying && slot.prev != nil && !slot.prev.DeploymentStatus.IsCanary() {
			p.downgradeNonCanary = true
			p.minJobVersion = slot.prev.Job.Version
		}
		a.result.place = append(a.result.place, p)
		g.desiredChanges.Place++
	}
}

// rolloutPerNode makes a group's placements and destructive updates through
// its deployment and returns whether the group's part of the deployment is
// complete.
//
// Each canary replaces the allocation on its node, and the other updates wait
// until the canaries are promoted. After that, max_parallel limits how many of
// the deployment's allocations may be updating but not yet healthy.
// Placements on new nodes are never held back.
func (a *allocReconciler) rolloutPerNode(g *perNodeGroup, place []*perNodeSlot, destructive []*structs.Allocation) bool {
	tg := g.tg
	dstate, existingDeployment := a.initializeDeploymentState(tg.Name, tg)
	if !existingDeployment {
		dstate.DesiredTotal = g.desiredTotal()
		if len(destructive) > 0 {
			dstate.DesiredCanaries = perNodeCanaries(tg.Update, dstate.DesiredTotal)
		}
	}

	// Updates go node by node in a fixed order, so successive evaluations
	// pick the same canaries and replacements.
	slices.SortFunc(destructive, func(x, y *structs.Allocation) int {
		return cmp.Compare(x.NodeID, y.NodeID)
	})
	destructiveSet := make(allocSet, len(destructive))
	for _, alloc := range destructive {
		destructiveSet[alloc.ID] = alloc
	}

	isCanarying := dstate.DesiredCanaries > 0 && !dstate.Promoted
	a.placeSlots(g, place, isCanarying)

	var now []*structs.Allocation
	switch {
	case isCanarying && !a.deploymentPaused && !a.deploymentFailed:
		placedCanaries := 0
		for f := range g.allocFacts() {
			if f.has(allocInDeployment | allocCanary) {
				placedCanaries++
			}
		}
		need := min(max(dstate.DesiredCanaries-placedCanaries, 0), len(destructive))
		for _, alloc := range destructive[:need] {
			a.result.stop = append(a.result.stop, allocStopResult{
				alloc:             alloc,
				statusDescription: allocUpdating,
			})
			a.result.place = append(a.result.place, allocPlaceResult{
				name:          alloc.Name,
				canary:        true,
				taskGroup:     tg,
				previousAlloc: alloc,
				nodeID:        alloc.NodeID,
			})
		}
		g.desiredChanges.Canary += uint64(need) // #nosec G115 -- need is clamped to zero or more
		destructive = destructive[need:]
	case !isCanarying:
		limit := a.deploymentUpdateLimit(tg.Update.MaxParallel, g.allocFacts())
		now = destructive[:min(limit, len(destructive))]
		destructive = destructive[len(now):]
	}

	g.desiredChanges.DestructiveUpdate += uint64(len(now))
	g.desiredChanges.Ignore += uint64(len(destructive))
	a.replacePerNode(tg, now)
	a.createDeployment(tg.Name, tg.Update, existingDeployment, dstate, g.needed, destructiveSet)

	// An allocation waiting for its node keeps the deployment open, as the
	// node may come back still running an older version.
	if a.deployment == nil || isCanarying || g.waiting > 0 {
		return false
	}
	return !slices.ContainsFunc(g.slots, (*perNodeSlot).holdsCompletion)
}

// updateDeploymentTotals keeps a running deployment's desired totals in step
// with its groups' nodes as they join and leave. The totals ride on the
// deployment's status update when there is one.
func (a *allocReconciler) updateDeploymentTotals(groups []*perNodeGroup) {
	d := a.deployment
	if d == nil || d == a.result.deployment || !d.Active() {
		return
	}

	totals := make(map[string]int)
	for _, g := range groups {
		if g.tg == nil {
			continue
		}
		if dstate := d.TaskGroups[g.tg.Name]; dstate != nil {
			if total := g.desiredTotal(); total != dstate.DesiredTotal {
				totals[g.tg.Name] = total
			}
		}
	}
	if len(totals) == 0 {
		return
	}

	for _, u := range a.result.deploymentUpdates {
		if u.DeploymentID == d.ID {
			u.DesiredTotals = totals
			return
		}
	}
	a.result.deploymentUpdates = append(a.result.deploymentUpdates, &structs.DeploymentStatusUpdate{
		DeploymentID:  d.ID,
		DesiredTotals: totals,
	})
}

// perNodeCanaries returns how many canaries a per-node group places: its
// canary setting is a percentage of the allocations it runs, rounded up, and
// never more than max_parallel or than there are allocations.
func perNodeCanaries(update *structs.UpdateStrategy, desired int) int {
	return min((update.Canary*desired+99)/100, update.MaxParallel, desired)
}

// replacePerNode replaces each allocation with one of the group's current
// version on the same node.
func (a *allocReconciler) replacePerNode(tg *structs.TaskGroup, allocs []*structs.Allocation) {
	for _, alloc := range allocs {
		a.result.destructiveUpdate = append(a.result.destructiveUpdate, allocDestructiveResult{
			placeName:             alloc.Name,
			placeTaskGroup:        tg,
			stopAlloc:             alloc,
			stopStatusDescription: allocUpdating,
		})
	}
}
