// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"errors"
	"testing"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

var errNodePoolLookup = errors.New("node pool lookup failed")

// nodePoolErrState fails the node pool lookup that setJob depends on.
type nodePoolErrState struct {
	State
}

func (nodePoolErrState) NodePoolByName(memdb.WatchSet, string) (*structs.NodePool, error) {
	return nil, errNodePoolLookup
}

// TestScheduler_SetJobErrorFailsEval checks that a state lookup failure while
// configuring the placement stack fails the evaluation instead of scheduling
// with an unconfigured stack.
func TestScheduler_SetJobErrorFailsEval(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		factory Factory
		job     func() *structs.Job
	}{
		{"service", NewServiceScheduler, mock.Job},
		{"system", NewSystemScheduler, mock.SystemJob},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			h := NewHarness(t)
			must.NoError(t, h.State.UpsertNode(structs.MsgTypeTestSetup, h.NextIndex(), mock.Node()))
			job := tc.job()
			must.NoError(t, h.State.UpsertJob(structs.MsgTypeTestSetup, h.NextIndex(), nil, job))
			eval := &structs.Evaluation{
				Namespace:   structs.DefaultNamespace,
				ID:          uuid.Generate(),
				Priority:    job.Priority,
				TriggeredBy: structs.EvalTriggerJobRegister,
				JobID:       job.ID,
				Status:      structs.EvalStatusPending,
			}
			must.NoError(t, h.State.UpsertEvals(structs.MsgTypeTestSetup, h.NextIndex(), []*structs.Evaluation{eval}))

			sched := tc.factory(testlog.HCLogger(t), make(chan interface{}, 16),
				nodePoolErrState{State: h.Snapshot()}, h)
			err := sched.Process(eval)
			must.ErrorContains(t, err, "failed to get job node pool")
			must.Len(t, 0, h.Plans)
		})
	}
}
