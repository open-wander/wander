// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/pointer"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

// reconcilePerNode runs the reconciler for a system or sysbatch job, which
// places the group's count on every ready node, without deployments.
func reconcilePerNode(t *testing.T, updateFn allocUpdateType, job *structs.Job,
	allocs []*structs.Allocation, tainted map[string]*structs.Node,
	ready []*structs.Node, notReady map[string]struct{}) *reconcileResults {
	t.Helper()

	r := NewAllocReconciler(testlog.HCLogger(t), updateFn, job.Type == structs.JobTypeSysBatch,
		job.ID, job, nil, allocs, tainted, uuid.Generate(), 50, true)
	r.placePerNode(ready, notReady, nil, nil, false)
	return r.Compute()
}

// nodeAlloc returns a running allocation of the job's group on the node, named
// after the job as the system scheduler names them.
func nodeAlloc(job *structs.Job, group string, idx uint, nodeID string) *structs.Allocation {
	return &structs.Allocation{
		ID:            uuid.Generate(),
		Namespace:     job.Namespace,
		JobID:         job.ID,
		Job:           job,
		TaskGroup:     group,
		Name:          structs.AllocName(job.Name, group, idx),
		NodeID:        nodeID,
		ClientStatus:  structs.AllocClientStatusRunning,
		DesiredStatus: structs.AllocDesiredStatusRun,
	}
}

// olderVersion returns a copy of the job as it was before its last change.
func olderVersion(job *structs.Job) *structs.Job {
	old := job.Copy()
	old.JobModifyIndex--
	return old
}

// perNodePlacements returns each placement as "<node ID> <name>", sorted.
func perNodePlacements(place []allocPlaceResult) []string {
	out := make([]string, 0, len(place))
	for _, p := range place {
		out = append(out, p.nodeID+" "+p.name)
	}
	slices.Sort(out)
	return out
}

func TestReconciler_PerNode_SysbatchFinished(t *testing.T) {
	ci.Parallel(t)

	// A finished sysbatch allocation is not run again unless the job has
	// changed since it ran.
	job := mock.SystemBatchJob()
	job.TaskGroups[0].Count = 2
	node := newNode("node1")

	t.Run("current job", func(t *testing.T) {
		done := nodeAlloc(job, "pinger", 0, node.ID)
		done.ClientStatus = structs.AllocClientStatusComplete

		r := reconcilePerNode(t, allocUpdateFnDestructive, job,
			[]*structs.Allocation{done}, nil, []*structs.Node{node}, nil)

		assertResults(t, r, &resultExpectation{
			place: 1,
			desiredTGUpdates: map[string]*structs.DesiredUpdates{
				"pinger": {Place: 1, Ignore: 1},
			},
		})
		must.Eq(t, []string{node.ID + " my-sysbatch.pinger[1]"}, perNodePlacements(r.place))
	})

	t.Run("outdated job", func(t *testing.T) {
		done := nodeAlloc(olderVersion(job), "pinger", 0, node.ID)
		done.ClientStatus = structs.AllocClientStatusComplete

		r := reconcilePerNode(t, allocUpdateFnDestructive, job,
			[]*structs.Allocation{done}, nil, []*structs.Node{node}, nil)

		assertResults(t, r, &resultExpectation{
			place:       1,
			destructive: 1,
			desiredTGUpdates: map[string]*structs.DesiredUpdates{
				"pinger": {Place: 1, DestructiveUpdate: 1},
			},
		})
		must.Eq(t, done.ID, r.destructiveUpdate[0].stopAlloc.ID)
	})

	t.Run("outdated job, in place", func(t *testing.T) {
		// The update function ignores a finished alloc when the change could
		// be made in place. Nothing is sent to the client, but `job plan`
		// still counts it as an in-place update.
		done := nodeAlloc(olderVersion(job), "pinger", 0, node.ID)
		done.ClientStatus = structs.AllocClientStatusComplete

		r := reconcilePerNode(t, allocUpdateFnIgnore, job,
			[]*structs.Allocation{done}, nil, []*structs.Node{node}, nil)

		assertResults(t, r, &resultExpectation{
			place: 1,
			desiredTGUpdates: map[string]*structs.DesiredUpdates{
				"pinger": {Place: 1, InPlaceUpdate: 1},
			},
		})
	})
}

func TestReconciler_PerNode_Placements(t *testing.T) {
	ci.Parallel(t)

	// Only a ready node gets a placement; a draining or down node does not.
	job := mock.SystemJob()
	good := mock.Node()
	drain := mock.DrainNode()
	dead := mock.Node()
	dead.Status = structs.NodeStatusDown

	tainted := map[string]*structs.Node{drain.ID: drain, dead.ID: dead}
	r := reconcilePerNode(t, allocUpdateFnDestructive, job, nil, tainted,
		[]*structs.Node{good}, map[string]struct{}{drain.ID: {}})

	assertResults(t, r, &resultExpectation{
		place: 1,
		desiredTGUpdates: map[string]*structs.DesiredUpdates{
			"web": {Place: 1},
		},
	})
	must.Eq(t, []string{good.ID + " my-job.web[0]"}, perNodePlacements(r.place))
}

func TestReconciler_PerNode_Stops(t *testing.T) {
	ci.Parallel(t)

	job := mock.SystemJob()
	node := mock.Node()

	// Two allocations with one name on a node are each compared with the job,
	// as the system scheduler did, so the older one is replaced rather than
	// stopped.
	allocs := []*structs.Allocation{
		nodeAlloc(olderVersion(job), "web", 0, node.ID),
		nodeAlloc(job, "web", 0, node.ID),
		nodeAlloc(job, "something-else", 0, node.ID),
	}

	r := reconcilePerNode(t, allocUpdateFnDestructive, job, allocs, nil,
		[]*structs.Node{node}, nil)

	assertResults(t, r, &resultExpectation{
		destructive: 1,
		stop:        1,
		desiredTGUpdates: map[string]*structs.DesiredUpdates{
			"web":            {Ignore: 1, DestructiveUpdate: 1},
			"something-else": {Stop: 1},
		},
	})
	must.Eq(t, allocs[0].ID, r.destructiveUpdate[0].stopAlloc.ID)
	must.Eq(t, allocs[2].ID, r.stop[0].alloc.ID)
	must.Eq(t, allocNotNeeded, r.stop[0].statusDescription)
}

func TestReconciler_PerNode_NotReadyNode(t *testing.T) {
	ci.Parallel(t)

	job := mock.SystemJob()

	ineligible := mock.Node()
	ineligible.SchedulingEligibility = structs.NodeSchedulingIneligible
	notReady := map[string]struct{}{ineligible.ID: {}}

	// A finished allocation is neither counted nor acted on.
	done := nodeAlloc(job, "web", 0, ineligible.ID)
	done.ClientStatus = structs.AllocClientStatusComplete

	testCases := []struct {
		name   string
		nodeID string
		expect *resultExpectation
	}{
		{
			name:   "alloc on a not ready node is left alone",
			nodeID: ineligible.ID,
			expect: &resultExpectation{
				desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {Ignore: 1}},
			},
		},
		{
			name:   "alloc on a node outside the job's nodes is stopped",
			nodeID: uuid.Generate(),
			expect: &resultExpectation{
				stop:             1,
				desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {Stop: 1}},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			alloc := nodeAlloc(job, "web", 0, tc.nodeID)
			r := reconcilePerNode(t, allocUpdateFnDestructive, job,
				[]*structs.Allocation{alloc, done}, nil, nil, notReady)
			assertResults(t, r, tc.expect)
		})
	}
}

func TestReconciler_PerNode_DrainingNode(t *testing.T) {
	ci.Parallel(t)

	job := mock.SystemJob()
	drain := mock.DrainNode()

	migrating := nodeAlloc(olderVersion(job), "web", 0, drain.ID)
	migrating.DesiredTransition.Migrate = new(true)
	staying := nodeAlloc(job, "web", 0, drain.ID)
	done := nodeAlloc(job, "web", 0, drain.ID)
	done.ClientStatus = structs.AllocClientStatusComplete

	r := reconcilePerNode(t, allocUpdateFnDestructive, job,
		[]*structs.Allocation{migrating, staying, done},
		map[string]*structs.Node{drain.ID: drain}, nil, map[string]struct{}{drain.ID: {}})

	assertResults(t, r, &resultExpectation{
		stop: 1,
		desiredTGUpdates: map[string]*structs.DesiredUpdates{
			"web": {Migrate: 1, Ignore: 1},
		},
	})
	must.Eq(t, migrating.ID, r.stop[0].alloc.ID)
	must.Eq(t, allocNodeTainted, r.stop[0].statusDescription)
}

func TestReconciler_PerNode_LostNode(t *testing.T) {
	ci.Parallel(t)

	job := mock.SystemJob()
	dead := mock.Node()
	dead.Status = structs.NodeStatusDown

	allocs := []*structs.Allocation{
		nodeAlloc(job, "web", 0, dead.ID),
		nodeAlloc(olderVersion(job), "web", 0, dead.ID),
	}

	r := reconcilePerNode(t, allocUpdateFnDestructive, job, allocs,
		map[string]*structs.Node{dead.ID: dead}, nil, nil)

	assertResults(t, r, &resultExpectation{
		stop:             2,
		desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {}},
	})
	for _, stop := range r.stop {
		must.Eq(t, structs.AllocClientStatusLost, stop.clientStatus)
		must.Eq(t, allocLost, stop.statusDescription)
	}
}

func TestReconciler_PerNode_DisconnectedNode(t *testing.T) {
	ci.Parallel(t)

	job := mock.SystemJob()
	job.TaskGroups[0].MaxClientDisconnect = pointer.Of(time.Hour)

	ready := mock.Node()
	disconnected := mock.Node()
	disconnected.Status = structs.NodeStatusDisconnected
	tainted := map[string]*structs.Node{disconnected.ID: disconnected}

	unknownAt := func(at time.Time) *structs.AllocState {
		return &structs.AllocState{
			Field: structs.AllocStateFieldClientStatus,
			Value: structs.AllocClientStatusUnknown,
			Time:  at,
		}
	}

	testCases := []struct {
		name         string
		node         *structs.Node
		clientStatus string
		states       []*structs.AllocState
		changed      bool
		expect       *resultExpectation
		check        func(*testing.T, *structs.Allocation, *reconcileResults)
	}{
		{
			name:         "running alloc on a disconnected node is marked unknown",
			node:         disconnected,
			clientStatus: structs.AllocClientStatusRunning,
			expect: &resultExpectation{
				disconnectUpdates: 1,
				desiredTGUpdates:  map[string]*structs.DesiredUpdates{"web": {}},
			},
			check: func(t *testing.T, alloc *structs.Allocation, r *reconcileResults) {
				must.Eq(t, structs.AllocClientStatusUnknown, r.disconnectUpdates[alloc.ID].ClientStatus)

				// Unlike a service job, nothing is evaluated when the
				// disconnect expires; the next evaluation finds it lost.
				must.MapEmpty(t, r.desiredFollowupEvals)
			},
		},
		{
			name:         "disconnected alloc reconnects",
			node:         ready,
			clientStatus: structs.AllocClientStatusRunning,
			states:       []*structs.AllocState{unknownAt(time.Now().Add(-time.Minute))},
			expect: &resultExpectation{
				reconnectUpdates: 1,
				desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {InPlaceUpdate: 1}},
			},
			check: func(t *testing.T, alloc *structs.Allocation, r *reconcileResults) {
				must.False(t, r.reconnectUpdates[alloc.ID].NeedsToReconnect())
			},
		},
		{
			name:         "disconnected alloc reconnects to a changed job",
			node:         ready,
			clientStatus: structs.AllocClientStatusRunning,
			states:       []*structs.AllocState{unknownAt(time.Now().Add(-time.Minute))},
			changed:      true,
			expect: &resultExpectation{
				destructive:      1,
				desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {DestructiveUpdate: 1}},
			},
			check: func(t *testing.T, alloc *structs.Allocation, r *reconcileResults) {
				// The stopped allocation carries the reconnect.
				must.Eq(t, alloc.ID, r.destructiveUpdate[0].stopAlloc.ID)
				must.False(t, r.destructiveUpdate[0].stopAlloc.NeedsToReconnect())
			},
		},
		{
			name:         "reconnected alloc is left alone",
			node:         ready,
			clientStatus: structs.AllocClientStatusRunning,
			states: []*structs.AllocState{
				unknownAt(time.Now().Add(-time.Minute)),
				{
					Field: structs.AllocStateFieldClientStatus,
					Value: structs.AllocClientStatusRunning,
					Time:  time.Now(),
				},
			},
			expect: &resultExpectation{
				desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {Ignore: 1}},
			},
		},
		{
			name:         "disconnected alloc is lost when it expires",
			node:         disconnected,
			clientStatus: structs.AllocClientStatusUnknown,
			states:       []*structs.AllocState{unknownAt(time.Now().Add(-10 * time.Hour))},
			expect: &resultExpectation{
				stop:             1,
				desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {}},
			},
			check: func(t *testing.T, _ *structs.Allocation, r *reconcileResults) {
				must.Eq(t, structs.AllocClientStatusLost, r.stop[0].clientStatus)
			},
		},
		{
			name:         "disconnected alloc waits for its node",
			node:         disconnected,
			clientStatus: structs.AllocClientStatusUnknown,
			states:       []*structs.AllocState{unknownAt(time.Now())},
			expect: &resultExpectation{
				desiredTGUpdates: map[string]*structs.DesiredUpdates{"web": {Ignore: 1}},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			allocJob := job
			if tc.changed {
				allocJob = olderVersion(job)
			}
			alloc := nodeAlloc(allocJob, "web", 0, tc.node.ID)
			alloc.ClientStatus = tc.clientStatus
			alloc.AllocStates = tc.states

			var readyNodes []*structs.Node
			if tc.node.Status == structs.NodeStatusReady {
				readyNodes = []*structs.Node{tc.node}
			}

			r := reconcilePerNode(t, allocUpdateFnDestructive, job,
				[]*structs.Allocation{alloc}, tainted, readyNodes, nil)
			assertResults(t, r, tc.expect)
			if tc.check != nil {
				tc.check(t, alloc, r)
			}
		})
	}
}

func TestReconciler_PerNode_AcrossNodes(t *testing.T) {
	ci.Parallel(t)

	job := mock.SystemJob()
	other := job.TaskGroups[0].Copy()
	other.Name = "other"
	job.TaskGroups = append(job.TaskGroups, other)
	old := olderVersion(job)

	foo, bar, baz, hasTerm := newNode("foo"), newNode("bar"), newNode("baz"), newNode("has-term")
	drain := mock.DrainNode()
	dead := mock.Node()
	dead.Status = structs.NodeStatusDown

	updated := nodeAlloc(old, "web", 0, baz.ID)
	current := nodeAlloc(job, "web", 0, bar.ID)
	migrating := nodeAlloc(old, "web", 0, drain.ID)
	migrating.DesiredTransition.Migrate = new(true)
	lost := nodeAlloc(old, "web", 0, dead.ID)
	finished := nodeAlloc(job, "web", 0, hasTerm.ID)
	finished.ClientStatus = structs.AllocClientStatusComplete

	r := reconcilePerNode(t, allocUpdateFnDestructive, job,
		[]*structs.Allocation{updated, current, migrating, lost, finished},
		map[string]*structs.Node{drain.ID: drain, dead.ID: dead},
		[]*structs.Node{foo, bar, baz, hasTerm},
		map[string]struct{}{drain.ID: {}})

	assertResults(t, r, &resultExpectation{
		place:       6,
		destructive: 1,
		stop:        2,
		desiredTGUpdates: map[string]*structs.DesiredUpdates{
			"web":   {Place: 2, Ignore: 1, Migrate: 1, DestructiveUpdate: 1},
			"other": {Place: 4},
		},
	})

	expected := []string{
		foo.ID + " my-job.web[0]",
		hasTerm.ID + " my-job.web[0]",
		foo.ID + " my-job.other[0]",
		bar.ID + " my-job.other[0]",
		baz.ID + " my-job.other[0]",
		hasTerm.ID + " my-job.other[0]",
	}
	slices.Sort(expected)
	must.Eq(t, expected, perNodePlacements(r.place))
	must.Eq(t, updated.ID, r.destructiveUpdate[0].stopAlloc.ID)

	// The replacement of a finished allocation follows it on its node.
	for _, p := range r.place {
		if p.nodeID == hasTerm.ID && p.taskGroup.Name == "web" {
			must.Eq(t, finished, p.previousAlloc)
		}
	}
}

func TestReconciler_PerNode_RollingLimit(t *testing.T) {
	ci.Parallel(t)

	testCases := []struct {
		name        string
		groups      int
		nodes       int
		maxParallel int
		destructive int
		limited     bool
	}{
		{name: "no update block", groups: 1, nodes: 4, destructive: 4},
		{name: "limit less than updates", groups: 1, nodes: 4, maxParallel: 2, destructive: 2, limited: true},
		{name: "limit equal to updates", groups: 1, nodes: 4, maxParallel: 4, destructive: 4},
		{name: "limit greater than updates", groups: 1, nodes: 4, maxParallel: 6, destructive: 4},
		{name: "limit shared across groups", groups: 2, nodes: 2, maxParallel: 3, destructive: 3, limited: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			job := mock.SystemJob()
			for i := 1; i < tc.groups; i++ {
				tg := job.TaskGroups[0].Copy()
				tg.Name = "web" + string(rune('a'+i))
				job.TaskGroups = append(job.TaskGroups, tg)
			}
			if tc.maxParallel > 0 {
				job.Update = structs.UpdateStrategy{Stagger: 30 * time.Second, MaxParallel: tc.maxParallel}
			}
			old := olderVersion(job)

			var nodes []*structs.Node
			var allocs []*structs.Allocation
			for range tc.nodes {
				node := mock.Node()
				nodes = append(nodes, node)
				for _, tg := range job.TaskGroups {
					allocs = append(allocs, nodeAlloc(old, tg.Name, 0, node.ID))
				}
			}

			r := reconcilePerNode(t, allocUpdateFnDestructive, job, allocs, nil, nodes, nil)

			must.Len(t, tc.destructive, r.destructiveUpdate)
			must.Eq(t, tc.limited, r.rollingLimitReached)

			// The plan annotations count every destructive update, as the
			// system scheduler did, not only those this evaluation makes.
			var annotated uint64
			for _, u := range r.desiredTGUpdates {
				annotated += u.DestructiveUpdate
			}
			must.Eq(t, uint64(tc.groups*tc.nodes), annotated)
		})
	}
}

func TestReconciler_PerNode_Deployment(t *testing.T) {
	ci.Parallel(t)

	// What each node runs before the evaluation.
	const (
		none      = "none"      // nothing yet
		old       = "old"       // the previous version of the job
		healthy   = "healthy"   // the current version, healthy in the deployment
		pending   = "pending"   // the current version, not yet healthy
		unhealthy = "unhealthy" // the current version, unhealthy in the deployment
		canary    = "canary"    // a healthy canary of the deployment
		misfit    = "misfit"    // nothing, and the group does not fit the node
		lost      = "lost"      // a healthy allocation in the deployment, on a node that is down
		oldClient = "oldClient" // the previous version, on a client too old for deployments
		oldMisfit = "oldMisfit" // nothing, on a client too old that the group does not fit
		failed    = "failed"    // the previous version, failed on its node
		away      = "away"      // the previous version, left unknown on a disconnected node
		back      = "back"      // the previous version, on a node back from being disconnected
	)

	type deployment struct {
		status          string
		desiredCanaries int
		promoted        bool
	}

	cases := []struct {
		name string

		canary     int
		off        bool        // a server cannot follow deployments
		deployment *deployment // the job's current deployment
		total      int         // its stored desired total, when not one per node
		nodes      []string

		expect      structs.DesiredUpdates
		destructive int
		canaries    int                      // canary placements, each replacing the allocation on its node
		downgrades  int                      // placements that get the latest promoted version
		created     *structs.DeploymentState // DesiredTotal and DesiredCanaries of a new deployment
		update      string                   // status the deployment moves to
		totals      map[string]int           // desired totals the running deployment moves to
	}{
		{
			name:    "first registration creates a deployment",
			nodes:   []string{none, none, none, none},
			expect:  structs.DesiredUpdates{Place: 4},
			created: &structs.DeploymentState{DesiredTotal: 4},
		},
		{
			name:        "updates start max_parallel at a time",
			nodes:       []string{old, old, old, old},
			expect:      structs.DesiredUpdates{DestructiveUpdate: 2, Ignore: 2},
			destructive: 2,
			created:     &structs.DeploymentState{DesiredTotal: 4},
		},
		{
			name:        "updates wait for health",
			deployment:  &deployment{},
			nodes:       []string{healthy, pending, old, old},
			expect:      structs.DesiredUpdates{DestructiveUpdate: 1, Ignore: 3},
			destructive: 1,
		},
		{
			name:       "an unhealthy allocation holds updates",
			deployment: &deployment{},
			nodes:      []string{unhealthy, old, old, old},
			expect:     structs.DesiredUpdates{Ignore: 4},
		},
		{
			name:     "canaries replace allocations on their nodes",
			canary:   50,
			nodes:    []string{old, old, old, old},
			expect:   structs.DesiredUpdates{Canary: 2, Ignore: 2},
			canaries: 2,
			created:  &structs.DeploymentState{DesiredTotal: 4, DesiredCanaries: 2},
		},
		{
			name:       "updates wait for promotion",
			canary:     50,
			deployment: &deployment{desiredCanaries: 2},
			nodes:      []string{canary, canary, old, old},
			expect:     structs.DesiredUpdates{Ignore: 4},
		},
		{
			name:        "promoted canaries let updates go on",
			canary:      50,
			deployment:  &deployment{desiredCanaries: 2, promoted: true},
			nodes:       []string{canary, canary, old, old},
			expect:      structs.DesiredUpdates{DestructiveUpdate: 2, Ignore: 2},
			destructive: 2,
		},
		{
			name:       "a new node is placed while canaries wait",
			canary:     25,
			deployment: &deployment{desiredCanaries: 1},
			nodes:      []string{canary, old, old, none},
			expect:     structs.DesiredUpdates{Place: 1, Ignore: 3},
		},
		{
			name:       "a paused deployment holds updates",
			deployment: &deployment{status: structs.DeploymentStatusPaused},
			nodes:      []string{healthy, old, old, old},
			expect:     structs.DesiredUpdates{Ignore: 4},
		},
		{
			name:       "a failed deployment holds updates",
			deployment: &deployment{status: structs.DeploymentStatusFailed},
			nodes:      []string{healthy, old, old, old},
			expect:     structs.DesiredUpdates{Ignore: 4},
		},
		{
			name:       "a healthy deployment completes",
			deployment: &deployment{},
			nodes:      []string{healthy, healthy, healthy, healthy},
			expect:     structs.DesiredUpdates{Ignore: 4},
			update:     structs.DeploymentStatusSuccessful,
		},
		{
			// The job-level update block rolls one at a time, and every
			// destructive update is counted.
			name:        "without deployments the current one is cancelled",
			off:         true,
			deployment:  &deployment{},
			nodes:       []string{old, old, old, old},
			expect:      structs.DesiredUpdates{DestructiveUpdate: 4},
			destructive: 1,
			update:      structs.DeploymentStatusCancelled,
		},
		{
			name:       "a node the group does not fit is left out",
			deployment: &deployment{},
			total:      3,
			nodes:      []string{healthy, healthy, healthy, misfit},
			expect:     structs.DesiredUpdates{Ignore: 3},
			update:     structs.DeploymentStatusSuccessful,
		},
		{
			name:     "canaries are a share of the nodes the group fits",
			canary:   30,
			nodes:    []string{old, old, old, misfit},
			expect:   structs.DesiredUpdates{Canary: 1, Ignore: 2},
			canaries: 1,
			created:  &structs.DeploymentState{DesiredTotal: 3, DesiredCanaries: 1},
		},
		{
			name:       "a node joining raises the total",
			deployment: &deployment{},
			total:      2,
			nodes:      []string{healthy, healthy, none},
			expect:     structs.DesiredUpdates{Place: 1, Ignore: 2},
			totals:     map[string]int{"web": 3},
		},
		{
			name:       "a lost node lowers the total",
			deployment: &deployment{},
			nodes:      []string{healthy, healthy, lost},
			expect:     structs.DesiredUpdates{Ignore: 2},
			update:     structs.DeploymentStatusSuccessful,
			totals:     map[string]int{"web": 2},
		},
		{
			name:       "an older client the group does not fit is left out",
			deployment: &deployment{},
			total:      3,
			nodes:      []string{healthy, healthy, healthy, oldMisfit},
			expect:     structs.DesiredUpdates{Ignore: 3},
			update:     structs.DeploymentStatusSuccessful,
		},
		{
			name:        "an older client running the job turns deployments off",
			deployment:  &deployment{},
			nodes:       []string{old, old, old, oldClient},
			expect:      structs.DesiredUpdates{DestructiveUpdate: 4},
			destructive: 1,
			update:      structs.DeploymentStatusCancelled,
		},
		{
			name:       "an older client does not release a paused deployment",
			deployment: &deployment{status: structs.DeploymentStatusPaused},
			nodes:      []string{healthy, old, old, oldClient},
			expect:     structs.DesiredUpdates{Ignore: 4},
		},
		{
			name:       "an older client does not release a failed deployment",
			deployment: &deployment{status: structs.DeploymentStatusFailed},
			nodes:      []string{healthy, old, old, oldClient},
			expect:     structs.DesiredUpdates{Ignore: 4},
		},
		{
			name:       "an older client does not release canaries waiting for promotion",
			canary:     50,
			deployment: &deployment{desiredCanaries: 2},
			nodes:      []string{canary, canary, old, oldClient},
			expect:     structs.DesiredUpdates{Ignore: 4},
		},
		{
			name:       "a failed allocation gets the promoted version while canaries wait",
			canary:     50,
			deployment: &deployment{desiredCanaries: 1},
			nodes:      []string{canary, old, failed},
			expect:     structs.DesiredUpdates{Place: 1, Ignore: 2},
			downgrades: 1,
		},
		{
			name:        "a failed allocation gets the current version once canaries are promoted",
			canary:      50,
			deployment:  &deployment{desiredCanaries: 1, promoted: true},
			nodes:       []string{canary, old, failed},
			expect:      structs.DesiredUpdates{Place: 1, DestructiveUpdate: 1, Ignore: 1},
			destructive: 1,
		},
		{
			name:       "a failed allocation gets the promoted version while an older client holds the canaries",
			canary:     50,
			deployment: &deployment{desiredCanaries: 2},
			nodes:      []string{canary, canary, failed, oldClient},
			expect:     structs.DesiredUpdates{Place: 1, Ignore: 3},
			downgrades: 1,
		},
		{
			name:       "a node away holds the deployment open but leaves the total",
			deployment: &deployment{},
			nodes:      []string{healthy, healthy, away},
			expect:     structs.DesiredUpdates{Ignore: 3},
			totals:     map[string]int{"web": 2},
		},
		{
			name:        "a deployment made while a node is away leaves it out of the total",
			nodes:       []string{old, old, away},
			expect:      structs.DesiredUpdates{DestructiveUpdate: 2, Ignore: 1},
			destructive: 2,
			created:     &structs.DeploymentState{DesiredTotal: 2},
		},
		{
			name:        "a node back from away is updated in the same deployment",
			canary:      50,
			deployment:  &deployment{desiredCanaries: 1, promoted: true},
			nodes:       []string{canary, healthy, back},
			expect:      structs.DesiredUpdates{DestructiveUpdate: 1, Ignore: 2},
			destructive: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := mock.SystemJob()
			job.Update = structs.UpdateStrategy{MaxParallel: 1, Stagger: 30 * time.Second}
			job.TaskGroups[0].Update = &structs.UpdateStrategy{
				MaxParallel:      2,
				Canary:           tc.canary,
				HealthCheck:      structs.UpdateStrategyHealthCheck_Checks,
				MinHealthyTime:   10 * time.Second,
				HealthyDeadline:  5 * time.Minute,
				ProgressDeadline: 10 * time.Minute,
			}
			job.TaskGroups[0].MaxClientDisconnect = pointer.Of(time.Hour)
			previous := olderVersion(job)

			var d *structs.Deployment
			var dstate *structs.DeploymentState
			if tc.deployment != nil {
				d = structs.NewDeployment(job, 50)
				if tc.deployment.status != "" {
					d.Status = tc.deployment.status
				}
				total := len(tc.nodes)
				if tc.total != 0 {
					total = tc.total
				}
				dstate = &structs.DeploymentState{
					DesiredTotal:    total,
					DesiredCanaries: tc.deployment.desiredCanaries,
					Promoted:        tc.deployment.promoted,
				}
				d.TaskGroups["web"] = dstate
			}

			var ready []*structs.Node
			var allocs []*structs.Allocation
			tainted := make(map[string]*structs.Node)
			misfits := make(map[string]bool)
			for i, state := range tc.nodes {
				node := newNode(fmt.Sprintf("node%d", i))
				node.Attributes["wander.version"] = "0.4.0"
				switch state {
				case lost:
					node.Status = structs.NodeStatusDown
					tainted[node.ID] = node
				case away:
					node.Status = structs.NodeStatusDisconnected
					tainted[node.ID] = node
				case oldClient, oldMisfit:
					node.Attributes["wander.version"] = "0.3.2"
				}
				if state != lost && state != away {
					ready = append(ready, node)
				}

				switch state {
				case none:
					continue
				case misfit, oldMisfit:
					misfits[node.ID] = true
					continue
				case old, oldClient:
					allocs = append(allocs, nodeAlloc(previous, "web", 0, node.ID))
					continue
				case failed, away, back:
					alloc := nodeAlloc(previous, "web", 0, node.ID)
					unknown := &structs.AllocState{
						Field: structs.AllocStateFieldClientStatus,
						Value: structs.AllocClientStatusUnknown,
						Time:  time.Now().Add(-time.Minute),
					}
					switch state {
					case failed:
						alloc.ClientStatus = structs.AllocClientStatusFailed
					case away:
						alloc.ClientStatus = structs.AllocClientStatusUnknown
						alloc.AllocStates = []*structs.AllocState{unknown}
					case back:
						alloc.AllocStates = []*structs.AllocState{unknown}
					}
					allocs = append(allocs, alloc)
					continue
				}

				alloc := nodeAlloc(job, "web", 0, node.ID)
				alloc.DeploymentID = d.ID
				switch state {
				case healthy, lost:
					alloc.DeploymentStatus = &structs.AllocDeploymentStatus{Healthy: pointer.Of(true)}
				case unhealthy:
					alloc.DeploymentStatus = &structs.AllocDeploymentStatus{Healthy: pointer.Of(false)}
				case canary:
					alloc.DeploymentStatus = &structs.AllocDeploymentStatus{Healthy: pointer.Of(true), Canary: true}
					dstate.PlacedCanaries = append(dstate.PlacedCanaries, alloc.ID)
				}
				allocs = append(allocs, alloc)
			}

			r := NewAllocReconciler(testlog.HCLogger(t), allocUpdateFnDestructive, false,
				job.ID, job, d, allocs, tainted, uuid.Generate(), 50, true)
			fits := func(_ *structs.TaskGroup, node *structs.Node) bool { return !misfits[node.ID] }
			r.placePerNode(ready, nil, fits, nil, !tc.off)
			res := r.Compute()

			must.Eq(t, tc.expect, *res.desiredTGUpdates["web"])
			must.Len(t, tc.destructive, res.destructiveUpdate)

			canaries, downgrades := 0, 0
			for _, p := range res.place {
				if p.canary {
					canaries++
					must.Eq(t, p.previousAlloc.NodeID, p.nodeID)
				}
				if p.downgradeNonCanary {
					downgrades++
					must.Eq(t, previous.Version, p.minJobVersion)
				}
			}
			must.Eq(t, tc.canaries, canaries)
			must.Eq(t, tc.downgrades, downgrades)
			replaced := 0
			for _, stop := range res.stop {
				if stop.statusDescription == allocUpdating {
					replaced++
				}
			}
			must.Eq(t, tc.canaries, replaced)

			if tc.created == nil {
				must.Nil(t, res.deployment)
			} else {
				must.NotNil(t, res.deployment)
				created := res.deployment.TaskGroups["web"]
				must.Eq(t, tc.created.DesiredTotal, created.DesiredTotal)
				must.Eq(t, tc.created.DesiredCanaries, created.DesiredCanaries)
			}

			var statuses []string
			var totals map[string]int
			for _, u := range res.deploymentUpdates {
				if u.Status != "" {
					statuses = append(statuses, u.Status)
				}
				if u.DesiredTotals != nil {
					totals = u.DesiredTotals
				}
			}
			if tc.update == "" {
				must.SliceEmpty(t, statuses)
			} else {
				must.Eq(t, []string{tc.update}, statuses)
			}
			must.Eq(t, tc.totals, totals)
		})
	}
}

func TestPerNodeCanaries(t *testing.T) {
	ci.Parallel(t)

	// Nomad 2.1.1 gives 3 nodes these canary counts. A count above the
	// number of nodes is capped, so the deployment can still be promoted.
	cases := []struct {
		canary, maxParallel, desired, want int
	}{
		{canary: 0, maxParallel: 10, desired: 3, want: 0},
		{canary: 1, maxParallel: 10, desired: 3, want: 1},
		{canary: 34, maxParallel: 10, desired: 3, want: 2},
		{canary: 67, maxParallel: 10, desired: 3, want: 3},
		{canary: 100, maxParallel: 2, desired: 3, want: 2},
		{canary: 50, maxParallel: 1, desired: 3, want: 1},
		{canary: 150, maxParallel: 10, desired: 3, want: 3},
	}
	for _, tc := range cases {
		update := &structs.UpdateStrategy{Canary: tc.canary, MaxParallel: tc.maxParallel}
		must.Eq(t, tc.want, perNodeCanaries(update, tc.desired),
			must.Sprintf("canary %d, max_parallel %d", tc.canary, tc.maxParallel))
	}
}
