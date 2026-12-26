// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
)

func TestJobEndpoint_Scale_TotalCountIsLimited(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	job := mock.Job()
	must.NoError(t, s.fsm.State().UpsertJob(structs.MsgTypeTestSetup, 1000, nil, job))

	req := &structs.JobScaleRequest{
		JobID: job.ID,
		Target: map[string]string{
			structs.ScalingTargetGroup: job.TaskGroups[0].Name,
		},
		Count: new(int64(structs.MaxJobTotalCount + 1)),
		WriteRequest: structs.WriteRequest{
			Region:    "global",
			Namespace: job.Namespace,
		},
	}
	var resp structs.JobRegisterResponse
	err := msgpackrpc.CallWithCodec(codec, "Job.Scale", req, &resp)
	must.ErrorContains(t, err, "total task group count")

	stored, err := s.fsm.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.EqOp(t, job.TaskGroups[0].Count, stored.TaskGroups[0].Count)
}

// A job stored above the limit must stay possible to bring back down, one
// group at a time.
func TestJobEndpoint_Scale_DownFromAboveTheLimit(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	job := mock.Job()
	job.TaskGroups[0].Count = structs.MaxJobTotalCount + 10
	must.NoError(t, s.fsm.State().UpsertJob(structs.MsgTypeTestSetup, 1000, nil, job))

	// Still above the limit afterwards.
	count := int64(structs.MaxJobTotalCount + 1)
	req := &structs.JobScaleRequest{
		JobID: job.ID,
		Target: map[string]string{
			structs.ScalingTargetGroup: job.TaskGroups[0].Name,
		},
		Count: &count,
		WriteRequest: structs.WriteRequest{
			Region:    "global",
			Namespace: job.Namespace,
		},
	}
	var resp structs.JobRegisterResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Scale", req, &resp))

	stored, err := s.fsm.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.EqOp(t, int(count), stored.TaskGroups[0].Count)
}
