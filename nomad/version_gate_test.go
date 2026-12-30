// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Job Version Gate Tests
//
// Project: Wander
//
// Covers the gates that hold named workload identities, Consul identities, task
// secrets, template once and run_on_first_render, and service kinds back until
// every server of the region runs a Wander version that can handle them, on
// every RPC that writes a job.
// -------------------------------------------------------------------------------

package nomad

import (
	"fmt"
	"net/rpc"
	"testing"
	"time"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// testRegionWithOlderServer starts a current server and joins a server that
// advertises the Wander version older, then returns the current server and an
// RPC client for it once both are members of the region.
func testRegionWithOlderServer(t *testing.T, older string) (*Server, rpc.ClientCodec) {
	t.Helper()

	s1, cleanup1 := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	t.Cleanup(cleanup1)
	s2, cleanup2 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 0
		c.NumSchedulers = 0
		c.WanderVersion = older
	})
	t.Cleanup(cleanup2)
	TestJoin(t, s1, s2)
	testutil.WaitForLeader(t, s1.RPC)
	testutil.WaitForResult(func() (bool, error) {
		return len(s1.serf.Members()) == 2, fmt.Errorf("members: %d", len(s1.serf.Members()))
	}, func(err error) { must.NoError(t, err) })
	return s1, rpcClient(t, s1)
}

// -------------------------------------------------------------------------
// GATE
// -------------------------------------------------------------------------

// TestServer_WorkloadIdentityVersionGate runs a current server alone and then
// beside a 0.1.2 server. Alone it passes. Beside the older server, a renewal
// with the same key, which writes nothing, succeeds; one that must record a new
// key is refused as recoverable with nothing written; a job that uses a named
// or Consul identity is refused, while a job without one still registers.
func TestServer_WorkloadIdentityVersionGate(t *testing.T) {
	ci.Parallel(t)

	t.Run("a single current server passes", func(t *testing.T) {
		s, cleanup := TestServer(t, nil)
		defer cleanup()
		testutil.WaitForLeader(t, s.RPC)

		must.NoError(t, s.checkWorkloadIdentityVersion())
	})

	t.Run("an older server blocks renewal and named identities", func(t *testing.T) {
		s1, codec := testRegionWithOlderServer(t, "0.1.2")

		err := s1.checkWorkloadIdentityVersion()
		must.ErrorIs(t, err, ErrWorkloadIdentityVersion)
		must.StrContains(t, err.Error(), `all servers in region "global" must be running Wander 0.2.0 or later`)

		node, alloc := testRenewalAlloc(t, s1)
		renew := &structs.RenewWorkloadIdentitiesRequest{
			NodeID:     node.ID,
			SecretID:   node.SecretID,
			AllocID:    alloc.ID,
			Identities: []*structs.WorkloadIdentityRef{{Owner: structs.TaskIdentityOwner("web"), IdentityName: "vault_default"}},
			Region:     "global",
		}
		var renewResp structs.RenewWorkloadIdentitiesResponse
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Node.RenewWorkloadIdentities", renew, &renewResp))
		must.Nil(t, renewResp.Error)

		_, _, err = s1.createRootKey(structs.EncryptionAlgorithmAES256GCM, structs.RootKeyStateActive, false, structs.WriteRequest{})
		must.NoError(t, err)
		renewResp = structs.RenewWorkloadIdentitiesResponse{}
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Node.RenewWorkloadIdentities", renew, &renewResp))
		must.NotNil(t, renewResp.Error)
		must.StrContains(t, renewResp.Error.Error(), "named workload identities refused")
		must.True(t, structs.IsRecoverable(renewResp.Error))
		stored, err := s1.fsm.State().AllocByID(nil, alloc.ID)
		must.NoError(t, err)
		must.Eq(t, alloc.SigningKeyIDs, stored.SigningKeyIDs)

		job := mock.Job()
		job.TaskGroups[0].Tasks[0].Identities = []*structs.WorkloadIdentity{
			{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour},
		}
		register := &structs.JobRegisterRequest{
			Job:    job,
			Region: "global", Namespace: job.Namespace,
		}
		var registerResp structs.JobRegisterResponse
		err = msgpackrpc.CallWithCodec(codec, "Job.Register", register, &registerResp)
		must.ErrorContains(t, err, `named workload identities refused: all servers in region "global" must be running Wander 0.2.0 or later`)

		withService := mock.Job()
		withService.TaskGroups[0].Tasks[0].Services[0].Identity = &structs.WorkloadIdentity{Audience: []string{"consul.io"}, TTL: time.Hour}
		register = &structs.JobRegisterRequest{
			Job:    withService,
			Region: "global", Namespace: withService.Namespace,
		}
		err = msgpackrpc.CallWithCodec(codec, "Job.Register", register, &registerResp)
		must.ErrorContains(t, err, "workload identities for Consul refused")

		plain := mock.Job()
		register = &structs.JobRegisterRequest{
			Job:    plain,
			Region: "global", Namespace: plain.Namespace,
		}
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Register", register, &registerResp))
	})

	t.Run("a 0.2.3 server blocks only Consul identities", func(t *testing.T) {
		_, codec := testRegionWithOlderServer(t, "0.2.3")

		refused := `workload identities for Consul refused: all servers in region "global" must be running Wander 0.3.0 or later`
		cases := []struct {
			name   string
			mutate func(*structs.Task)
			err    string
		}{
			{
				name: "named identity",
				mutate: func(task *structs.Task) {
					task.Identities = []*structs.WorkloadIdentity{{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour}}
				},
			},
			{
				name:   "task consul block",
				mutate: func(task *structs.Task) { task.Consul = &structs.Consul{} },
				err:    refused,
			},
			{
				name: "consul_default identity",
				mutate: func(task *structs.Task) {
					task.Identities = []*structs.WorkloadIdentity{{Name: structs.ConsulTaskIdentityName, Audience: []string{"consul.io"}, TTL: time.Hour}}
				},
				err: refused,
			},
			{
				name: "service identity",
				mutate: func(task *structs.Task) {
					task.Services[0].Identity = &structs.WorkloadIdentity{Audience: []string{"consul.io"}, TTL: time.Hour}
				},
				err: refused,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				job := mock.Job()
				tc.mutate(job.TaskGroups[0].Tasks[0])
				register := &structs.JobRegisterRequest{Job: job, Region: "global", Namespace: job.Namespace}
				var resp structs.JobRegisterResponse
				err := msgpackrpc.CallWithCodec(codec, "Job.Register", register, &resp)
				if tc.err == "" {
					must.NoError(t, err)
					return
				}
				must.ErrorContains(t, err, tc.err)
			})
		}
	})
}

// TestServer_SecretsVersionGate runs a current server beside a 0.2.3 server and
// expects a job with secrets refused by every RPC that writes or checks a job:
// register, plan, validate, revert, scale and dispatch. Jobs that already hold
// secrets are written straight to the state store, as an upgrade would leave them.
func TestServer_SecretsVersionGate(t *testing.T) {
	ci.Parallel(t)

	s1, codec := testRegionWithOlderServer(t, "0.2.3")
	state := s1.fsm.State()

	refused := `job secrets refused: all servers in region "global" must be running Wander 0.3.0 or later`
	withSecrets := func(job *structs.Job) *structs.Job {
		job.TaskGroups[0].Tasks[0].Secrets = []*structs.Secret{{Name: "s", Provider: "nomad", Path: "nomad/jobs/web"}}
		return job
	}

	t.Run("register", func(t *testing.T) {
		job := withSecrets(mock.Job())
		req := &structs.JobRegisterRequest{Job: job, Region: "global", Namespace: job.Namespace}
		var resp structs.JobRegisterResponse
		mustCoded(t, msgpackrpc.CallWithCodec(codec, "Job.Register", req, &resp), 503, refused)
	})

	t.Run("plan", func(t *testing.T) {
		job := withSecrets(mock.Job())
		req := &structs.JobPlanRequest{Job: job, Diff: true, Region: "global", Namespace: job.Namespace}
		var resp structs.JobPlanResponse
		mustCoded(t, msgpackrpc.CallWithCodec(codec, "Job.Plan", req, &resp), 503, refused)
	})

	t.Run("validate", func(t *testing.T) {
		job := withSecrets(mock.Job())
		req := &structs.JobValidateRequest{Job: job, Region: "global", Namespace: job.Namespace}
		var resp structs.JobValidateResponse
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Validate", req, &resp))
		must.StrContains(t, resp.Error, refused)
	})

	t.Run("revert", func(t *testing.T) {
		job := withSecrets(mock.Job())
		must.NoError(t, state.UpsertJob(structs.MsgTypeTestSetup, 1000, nil, job))
		plain := job.Copy()
		plain.TaskGroups[0].Tasks[0].Secrets = nil
		must.NoError(t, state.UpsertJob(structs.MsgTypeTestSetup, 1001, nil, plain))

		req := &structs.JobRevertRequest{JobID: job.ID, JobVersion: 0, Region: "global", Namespace: job.Namespace}
		var resp structs.JobRegisterResponse
		mustCoded(t, msgpackrpc.CallWithCodec(codec, "Job.Revert", req, &resp), 503, refused)
	})

	t.Run("scale", func(t *testing.T) {
		job := withSecrets(mock.Job())
		must.NoError(t, state.UpsertJob(structs.MsgTypeTestSetup, 1010, nil, job))

		req := &structs.JobScaleRequest{
			JobID:     job.ID,
			Target:    map[string]string{structs.ScalingTargetGroup: job.TaskGroups[0].Name},
			Count:     new(int64(2)),
			Region:    "global",
			Namespace: job.Namespace,
		}
		var resp structs.JobRegisterResponse
		mustCoded(t, msgpackrpc.CallWithCodec(codec, "Job.Scale", req, &resp), 503, refused)
	})

	t.Run("dispatch", func(t *testing.T) {
		job := withSecrets(mock.BatchJob())
		job.ParameterizedJob = &structs.ParameterizedJobConfig{Payload: structs.DispatchPayloadOptional}
		must.NoError(t, state.UpsertJob(structs.MsgTypeTestSetup, 1020, nil, job))

		req := &structs.JobDispatchRequest{JobID: job.ID, Region: "global", Namespace: job.Namespace}
		var resp structs.JobDispatchResponse
		mustCoded(t, msgpackrpc.CallWithCodec(codec, "Job.Dispatch", req, &resp), 503, refused)
	})
}

// TestServer_TemplateOnceVersionGate runs a current server alone and then beside
// a 0.2.3 server. Alone it registers a job that sets template once and
// run_on_first_render. Beside the older server, a job that sets either is
// refused, while a job with neither still registers.
func TestServer_TemplateOnceVersionGate(t *testing.T) {
	ci.Parallel(t)

	s1, cleanup1 := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup1()
	testutil.WaitForLeader(t, s1.RPC)
	codec := rpcClient(t, s1)

	template := func(once, runOnFirstRender bool) *structs.Template {
		return &structs.Template{
			EmbeddedTmpl: "x",
			DestPath:     "local/x",
			ChangeMode:   structs.TemplateChangeModeScript,
			ChangeScript: &structs.ChangeScript{Command: "/bin/true", RunOnFirstRender: runOnFirstRender},
			Once:         once,
		}
	}
	register := func(tmpl *structs.Template) error {
		job := mock.Job()
		job.TaskGroups[0].Tasks[0].Templates = []*structs.Template{tmpl}
		req := &structs.JobRegisterRequest{Job: job, Region: "global", Namespace: job.Namespace}
		var resp structs.JobRegisterResponse
		return msgpackrpc.CallWithCodec(codec, "Job.Register", req, &resp)
	}

	must.NoError(t, register(template(true, true)))

	s2, cleanup2 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 0
		c.NumSchedulers = 0
		c.WanderVersion = "0.2.3"
	})
	defer cleanup2()
	TestJoin(t, s1, s2)
	testutil.WaitForResult(func() (bool, error) {
		return len(s1.serf.Members()) == 2, fmt.Errorf("members: %d", len(s1.serf.Members()))
	}, func(err error) { must.NoError(t, err) })

	refused := `template once and run_on_first_render refused: all servers in region "global" must be running Wander 0.3.0 or later`

	testCases := []struct {
		name     string
		template *structs.Template
		refused  bool
	}{
		{name: "once", template: template(true, false), refused: true},
		{name: "run_on_first_render", template: template(false, true), refused: true},
		{name: "neither", template: template(false, false)},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := register(tc.template)
			if tc.refused {
				mustCoded(t, err, 503, refused)
			} else {
				must.NoError(t, err)
			}
		})
	}
}

// TestServer_ServiceKindVersionGate runs a current server alone and then beside
// a 0.2.3 server. Alone it registers a job whose service sets a kind. Beside the
// older server, which would drop the kind from its copy of the job, such a job
// is refused whichever service sets it, while a job without one still registers.
func TestServer_ServiceKindVersionGate(t *testing.T) {
	ci.Parallel(t)

	register := func(codec rpc.ClientCodec, job *structs.Job) error {
		req := &structs.JobRegisterRequest{Job: job, Region: "global", Namespace: job.Namespace}
		var resp structs.JobRegisterResponse
		return msgpackrpc.CallWithCodec(codec, "Job.Register", req, &resp)
	}

	t.Run("a single current server registers it", func(t *testing.T) {
		s, cleanup := TestServer(t, nil)
		defer cleanup()
		testutil.WaitForLeader(t, s.RPC)

		job := mock.Job()
		job.TaskGroups[0].Tasks[0].Services[0].Kind = "api-gateway"
		must.NoError(t, register(rpcClient(t, s), job))
	})

	t.Run("a 0.2.3 server blocks it", func(t *testing.T) {
		_, codec := testRegionWithOlderServer(t, "0.2.3")

		refused := `service kind refused: all servers in region "global" must be running Wander 0.3.0 or later`
		cases := []struct {
			name   string
			mutate func(*structs.TaskGroup)
			err    string
		}{
			{
				name:   "no kind",
				mutate: func(*structs.TaskGroup) {},
			},
			{
				name:   "task service",
				mutate: func(tg *structs.TaskGroup) { tg.Tasks[0].Services[0].Kind = "api-gateway" },
				err:    refused,
			},
			{
				name: "group service",
				mutate: func(tg *structs.TaskGroup) {
					tg.Services = []*structs.Service{{Name: "gw", PortLabel: "http", Kind: "mesh-gateway"}}
				},
				err: refused,
			},
			{
				name: "nomad service",
				mutate: func(tg *structs.TaskGroup) {
					tg.Tasks[0].Services = []*structs.Service{{Name: "web", PortLabel: "http", Provider: "nomad", Kind: "api-gateway"}}
				},
				err: refused,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				job := mock.Job()
				tc.mutate(job.TaskGroups[0])
				err := register(codec, job)
				if tc.err == "" {
					must.NoError(t, err)
					return
				}
				must.ErrorContains(t, err, tc.err)
			})
		}
	})
}

// Beside a 0.3.1 server, which would drop them from its copy of the job, a
// max_run_duration and the identities of a sidecar_task are refused.
func TestServer_0_4_0_VersionGates(t *testing.T) {
	ci.Parallel(t)

	_, codec := testRegionWithOlderServer(t, "0.3.1")
	needs := ` refused: all servers in region "global" must be running Wander 0.4.0 or later`
	withSidecar := func(st *structs.SidecarTask) *structs.Job {
		job := mock.ConnectJob()
		job.TaskGroups[0].Tasks[0].Services = nil
		job.TaskGroups[0].Services[0].Connect.SidecarTask = st
		return job
	}
	limited := mock.BatchJob()
	limited.TaskGroups[0].MaxRunDuration = new(time.Hour)

	cases := []struct {
		name string
		job  *structs.Job
		err  string
	}{
		{name: "no limit", job: mock.BatchJob()},
		{name: "limit", job: limited, err: "max_run_duration" + needs},
		{name: "sidecar without identities", job: withSidecar(&structs.SidecarTask{User: "envoy"})},
		{
			name: "sidecar default identity",
			job:  withSidecar(&structs.SidecarTask{Identity: &structs.WorkloadIdentity{Env: true}}),
			err:  "sidecar_task identities" + needs,
		},
		{
			name: "sidecar named identity",
			job: withSidecar(&structs.SidecarTask{Identities: []*structs.WorkloadIdentity{
				{Name: "billing", Audience: []string{"billing.example"}, TTL: time.Hour},
			}}),
			err: "sidecar_task identities" + needs,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &structs.JobRegisterRequest{Job: tc.job, WriteRequest: structs.WriteRequest{Region: "global", Namespace: tc.job.Namespace}}
			err := msgpackrpc.CallWithCodec(codec, "Job.Register", req, new(structs.JobRegisterResponse))
			if tc.err == "" {
				must.NoError(t, err)
				return
			}
			must.ErrorContains(t, err, tc.err)
		})
	}
}

// A server refuses what an older leader would drop before it forwards the
// request. The server here has no leader, so a request that passes the check
// fails with a different error.
func TestServer_VersionGate_BeforeForward(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 0
		c.WanderVersion = "0.3.1"
		c.RPCHoldTimeout = 50 * time.Millisecond
	})
	defer cleanup()
	codec := rpcClient(t, s)

	plain, limited := mock.BatchJob(), mock.BatchJob()
	limited.TaskGroups[0].MaxRunDuration = new(time.Minute)
	write := structs.WriteRequest{Region: "global", Namespace: structs.DefaultNamespace}

	for _, tc := range []struct {
		method  string
		args    any
		reply   any
		refused error
	}{
		{"Job.Register", &structs.JobRegisterRequest{Job: limited, WriteRequest: write}, new(structs.JobRegisterResponse), ErrMaxRunDurationVersion},
		{"Job.Register", &structs.JobRegisterRequest{Job: plain, WriteRequest: write}, new(structs.JobRegisterResponse), structs.ErrNoLeader},
		{"Job.Plan", &structs.JobPlanRequest{Job: limited, WriteRequest: write}, new(structs.JobPlanResponse), ErrMaxRunDurationVersion},
		{"Job.Plan", &structs.JobPlanRequest{Job: plain, WriteRequest: write}, new(structs.JobPlanResponse), structs.ErrNoLeader},
		{"Job.Dispatch", &structs.JobDispatchRequest{JobID: "j", Priority: 70, WriteRequest: write}, new(structs.JobDispatchResponse), ErrDispatchPriorityVersion},
		{"Job.Dispatch", &structs.JobDispatchRequest{JobID: "j", WriteRequest: write}, new(structs.JobDispatchResponse), structs.ErrNoLeader},
	} {
		must.ErrorContains(t, msgpackrpc.CallWithCodec(codec, tc.method, tc.args, tc.reply), tc.refused.Error())
	}
}
