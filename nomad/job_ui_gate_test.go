// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	wanderversion "github.com/open-wander/wander/version"
	"github.com/shoenig/test/must"
)

func TestJobEndpoint_Register_UIVersionGate(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)
	codec := rpcClient(t, s1)

	register := func(job *structs.Job) error {
		req := &structs.JobRegisterRequest{
			Job:    job,
			Region: "global", Namespace: job.Namespace,
		}
		var resp structs.JobRegisterResponse
		return msgpackrpc.CallWithCodec(codec, "Job.Register", req, &resp)
	}
	uiJob := func(id string) *structs.Job {
		job := mock.Job()
		job.ID = id
		job.UI = &structs.JobUIConfig{
			Description: "d",
			Links:       []*structs.JobUILink{{Label: "docs", URL: "https://docs.example"}},
		}
		return job
	}
	stored := func(id string) *structs.Job {
		job, err := s1.fsm.State().JobByID(nil, structs.DefaultNamespace, id)
		must.NoError(t, err)
		return job
	}

	advertiseWanderVersion(t, s1, "0.2.1")
	err := register(uiJob("ui-old"))
	mustCoded(t, err, 503, `job ui block refused: all servers in region "global" must be running Wander 0.2.2 or later`)
	must.Nil(t, stored("ui-old"))

	plain := mock.Job()
	plain.ID = "plain-old"
	must.NoError(t, register(plain))
	must.NotNil(t, stored("plain-old"))

	// An invalid block is refused as a client error before the gate applies.
	bad := uiJob("ui-bad-old")
	bad.UI.Links[0].URL = "javascript:alert(1)"
	mustCoded(t, register(bad), 400, "ui.link[0].url must use the http or https scheme")

	advertiseWanderVersion(t, s1, wanderversion.GetVersion().VersionNumber())
	must.NoError(t, register(uiJob("ui-new")))
	got := stored("ui-new")
	must.NotNil(t, got.UI)
	must.Eq(t, "https://docs.example", got.UI.Links[0].URL)
	must.Eq(t, "docs", got.UI.Links[0].Label)
}

func TestJobEndpoint_Register_UIInvalid(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)
	codec := rpcClient(t, s1)

	job := mock.Job()
	job.UI = &structs.JobUIConfig{Links: []*structs.JobUILink{
		{Label: "ok", URL: "https://ok.example"},
		{Label: "bad", URL: "ftp://x"},
	}}
	req := &structs.JobRegisterRequest{Job: job, Region: "global", Namespace: job.Namespace}
	var resp structs.JobRegisterResponse
	err := msgpackrpc.CallWithCodec(codec, "Job.Register", req, &resp)
	mustCoded(t, err, 400, "ui.link[1].url must use the http or https scheme")
}
