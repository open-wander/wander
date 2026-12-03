// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	wanderversion "github.com/open-wander/wander/version"
	"github.com/shoenig/test/must"
)

// A server older than Wander 0.1.2 does not know the Sticky field of a volume
// request and would drop it when it applies the job, so a job that uses it is
// refused while such a server is in the region. Other jobs are not affected.
func TestJobEndpoint_Register_StickyVersionGate(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)
	codec := rpcClient(t, s1)

	register := func(job *structs.Job) error {
		req := &structs.JobRegisterRequest{
			Job:          job,
			WriteRequest: structs.WriteRequest{Region: "global", Namespace: job.Namespace},
		}
		var resp structs.JobRegisterResponse
		return msgpackrpc.CallWithCodec(codec, "Job.Register", req, &resp)
	}
	stickyJob := func(id string) *structs.Job {
		job := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationPrivate)
		job.ID = id
		job.TaskGroups[0].Volumes["data"].Sticky = true
		return job
	}
	stored := func(id string) *structs.Job {
		job, err := s1.fsm.State().JobByID(nil, structs.DefaultNamespace, id)
		must.NoError(t, err)
		return job
	}

	advertiseWanderVersion(t, s1, "0.1.1")
	err := register(stickyJob("sticky-old"))
	mustCoded(t, err, 503, "sticky volumes need every server to run Wander 0.1.2 or later")
	must.Nil(t, stored("sticky-old"))

	plain := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationPrivate)
	plain.ID = "plain-old"
	must.NoError(t, register(plain))
	must.NotNil(t, stored("plain-old"))

	advertiseWanderVersion(t, s1, wanderversion.GetVersion().VersionNumber())
	must.NoError(t, register(stickyJob("sticky-new")))
	must.True(t, stored("sticky-new").TaskGroups[0].Volumes["data"].Sticky)
}
