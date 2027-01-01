// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"iter"
	"time"

	"github.com/open-wander/wander/nomad/structs"
)

// slotFacts is what one evaluation knows about a slot of a per-node group, a
// bit per fact. It is never stored, so bits may be renumbered.
type slotFacts uint16

// The slot facts.
const (
	factAlloc       slotFacts = 1 << iota // a live allocation stays in the slot
	factPlace                             // the slot is empty and the group fits its node
	factOldClient                         // the node's client cannot follow a system job deployment
	factInPlace                           // the allocation needs an in-place update
	factDestructive                       // the allocation needs a destructive update
)

// The masks decisions and counts are made from: a slot that keeps or gets an
// allocation counts towards its group's desired total, and one with a change
// still to make holds up the deployment.
const (
	factsCounted    = factAlloc | factPlace
	factsUnfinished = factPlace | factInPlace | factDestructive
)

// has reports whether the slot has every fact in want.
func (f slotFacts) has(want slotFacts) bool {
	return f&want == want
}

// hasAny reports whether the slot has at least one fact in mask.
func (f slotFacts) hasAny(mask slotFacts) bool {
	return f&mask != 0
}

// tripsGate reports whether the slot keeps its job from rolling out through a
// deployment: the job runs, or would run, on a node that cannot follow one.
func (f slotFacts) tripsGate() bool {
	return f.has(factOldClient) && f.hasAny(factsCounted)
}

// allocFacts is what one evaluation knows about an allocation and its node, a
// bit per fact, and the class the reconciler sorts it into. It is never
// stored, so bits may be renumbered.
type allocFacts uint32

// The allocation facts: its own state, its desired and client status, its
// node, its state in the current deployment, then its class. The node facts
// are only set when the node is tainted: draining, down, disconnected, or gone
// from the state store.
const (
	allocTerminal      allocFacts = 1 << iota // the server or its client has stopped it
	allocRanOK                                // every task finished successfully
	allocMigrate                              // a drain has asked for it to migrate
	allocCanDisconnect                        // it may wait out a disconnect, by max_client_disconnect
	allocReconnect                            // it is coming back from a disconnect
	allocExpired                              // its disconnect has outlasted max_client_disconnect
	jobSysBatch                               // its job is a sysbatch job
	desiredRun                                // the server wants it running
	desiredStop                               // the server has stopped it
	desiredEvict                              // the server has evicted it
	clientRunning                             // its client reports it running
	clientPending                             // its client reports it pending
	clientFailed                              // its client reports it failed
	clientUnknown                             // it is waiting out a disconnect
	clientComplete                            // its client reports it complete
	clientLost                                // it has been marked lost
	nodeTainted                               // its node is tainted
	nodeGone                                  // its node is gone from the state store
	nodeDown                                  // its node is down
	nodeDisconnected                          // its node is disconnected
	nodeReady                                 // its node is ready, as a draining one is
	allocInDeployment                         // it belongs to the current deployment
	allocHealthy                              // the deployment has marked it healthy
	allocUnhealthy                            // the deployment has marked it unhealthy
	allocCanary                               // it is one of the deployment's canaries
	classUntainted                            // it stays, or is replaced by a job change
	classMigrate                              // it moves off a draining node
	classLost                                 // it is lost
	classDisconnecting                        // it waits out its node's disconnect as unknown
	classReconnecting                         // it is back from a disconnect
	classIgnore                               // nothing is done with it
)

// desiredStatusFacts and clientStatusFacts give the bit for each allocation
// status.
var (
	desiredStatusFacts = map[string]allocFacts{
		structs.AllocDesiredStatusRun:   desiredRun,
		structs.AllocDesiredStatusStop:  desiredStop,
		structs.AllocDesiredStatusEvict: desiredEvict,
	}
	clientStatusFacts = map[string]allocFacts{
		structs.AllocClientStatusRunning:  clientRunning,
		structs.AllocClientStatusPending:  clientPending,
		structs.AllocClientStatusFailed:   clientFailed,
		structs.AllocClientStatusUnknown:  clientUnknown,
		structs.AllocClientStatusComplete: clientComplete,
		structs.AllocClientStatusLost:     clientLost,
	}
)

// has reports whether the allocation has every fact in want.
func (f allocFacts) has(want allocFacts) bool {
	return f&want == want
}

// hasAny reports whether the allocation has at least one fact in mask.
func (f allocFacts) hasAny(mask allocFacts) bool {
	return f&mask != 0
}

// notHealthy reports whether the allocation is in the deployment but not
// marked healthy: still waiting, or marked unhealthy.
func (f allocFacts) notHealthy() bool {
	return f.has(allocInDeployment) && !f.has(allocHealthy)
}

// deploymentFacts records what the current deployment knows about an
// allocation.
func (a *allocReconciler) deploymentFacts(alloc *structs.Allocation) allocFacts {
	if a.deployment == nil || alloc.DeploymentID != a.deployment.ID {
		return 0
	}
	f := allocInDeployment
	switch {
	case alloc.DeploymentStatus.IsHealthy():
		f |= allocHealthy
	case alloc.DeploymentStatus.IsUnhealthy():
		f |= allocUnhealthy
	}
	if alloc.DeploymentStatus.IsCanary() {
		f |= allocCanary
	}
	return f
}

// deploymentUpdateLimit returns how many destructive updates a group's
// deployment allows this evaluation, from the facts of the group's
// allocations: max_parallel, less those in it not yet healthy, and none while
// one is unhealthy or the deployment is paused or failed. A deployment this
// evaluation creates allows max_parallel.
func (a *allocReconciler) deploymentUpdateLimit(maxParallel int, facts iter.Seq[allocFacts]) int {
	switch {
	case a.deployment == nil:
		return maxParallel
	case a.deploymentPaused || a.deploymentFailed:
		return 0
	}
	limit := maxParallel
	for f := range facts {
		switch {
		case f.has(allocUnhealthy):
			return 0
		case f.notHealthy():
			limit--
		}
	}
	return max(limit, 0)
}

// statusFacts records an allocation's own state.
func statusFacts(alloc *structs.Allocation) allocFacts {
	f := desiredStatusFacts[alloc.DesiredStatus] | clientStatusFacts[alloc.ClientStatus]
	if alloc.TerminalStatus() {
		f |= allocTerminal
	}
	if alloc.RanSuccessfully() {
		f |= allocRanOK
	}
	if alloc.DesiredTransition.ShouldMigrate() {
		f |= allocMigrate
	}
	if alloc.Job != nil && alloc.Job.Type == structs.JobTypeSysBatch {
		f |= jobSysBatch
	}
	return f
}

// classifyAlloc records what is true of an allocation and its node.
// taintedNodes holds the nodes that are draining, down or disconnected, and
// nil for those gone from the state store.
func classifyAlloc(alloc *structs.Allocation, taintedNodes map[string]*structs.Node, serverSupportsDisconnectedClients bool, now time.Time) allocFacts {
	f := statusFacts(alloc)
	if alloc.SupportsDisconnectedClients(serverSupportsDisconnectedClients) {
		f |= allocCanDisconnect
		if f.hasAny(clientUnknown|clientRunning|clientFailed) && alloc.NeedsToReconnect() {
			f |= allocReconnect
		}
		if alloc.Expired(now) {
			f |= allocExpired
		}
	}

	node, tainted := taintedNodes[alloc.NodeID]
	if !tainted {
		return f
	}
	f |= nodeTainted
	switch {
	case node == nil:
		f |= nodeGone
	case node.TerminalStatus():
		f |= nodeDown
	case node.Status == structs.NodeStatusDisconnected:
		f |= nodeDisconnected
	case node.Status == structs.NodeStatusReady:
		f |= nodeReady
	}
	return f
}

// taintedClass sorts an allocation by its facts into one of filterByTainted's
// sets. A per-node allocation can only be replaced on its own node, so more of
// them are left alone: a finished one is left to the placement, which replaces
// it or, for sysbatch, keeps it; one the server cannot reach waits for its
// node or client instead of being replaced; and a draining node marks its
// allocations for migration in its own time.
func (f allocFacts) taintedClass(perNode bool) allocFacts {
	if perNode {
		switch {
		case f.has(allocTerminal):
			return classIgnore
		case f.has(allocMigrate):
			return classMigrate
		case f.has(nodeTainted | jobSysBatch | allocRanOK):
			// A sysbatch allocation whose tasks all finished has done its
			// work, so losing its node does not make it lost.
			return classIgnore
		case f.has(nodeDisconnected) && (!f.has(allocCanDisconnect) || f.has(clientPending)),
			f.has(clientUnknown|desiredRun) && !f.has(allocExpired),
			f.has(nodeTainted) && !f.hasAny(nodeGone|nodeDisconnected|nodeDown):
			return classIgnore
		}
	}

	switch {
	case f.has(allocReconnect | desiredRun | clientFailed):
		// A failed allocation coming back is handled as a failed reconnect.
		return classReconnecting
	case f.has(nodeDisconnected | allocCanDisconnect | clientRunning):
		return classDisconnecting
	case f.has(nodeDisconnected | allocCanDisconnect | clientPending),
		f.has(nodeDisconnected) && !f.has(allocCanDisconnect),
		f.has(nodeReady | allocReconnect | allocExpired):
		return classLost
	case f.has(nodeReady | allocReconnect):
		return classReconnecting
	case f.has(allocTerminal) && !f.has(allocReconnect):
		// A finished allocation is never migrated. One that may wait out a
		// disconnect is probably a stopped replacement.
		if f.has(allocCanDisconnect) {
			return classIgnore
		}
		return classUntainted
	case f.has(allocMigrate):
		return classMigrate
	case f.has(allocExpired):
		return classLost
	case f.has(allocCanDisconnect | clientUnknown | desiredRun):
		// An unknown allocation waits to reconnect.
		return classUntainted
	case f.has(allocReconnect | clientFailed | desiredStop):
		// A failed allocation coming back that the server has stopped.
		return classIgnore
	case !f.has(nodeTainted) && f.has(allocReconnect):
		return classReconnecting
	case f.hasAny(nodeGone | nodeDown):
		return classLost
	}
	return classUntainted
}
