// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Version Gate Tests
//
// Project: Wander
//
// Covers the gate that holds named workload identities back until every server
// of the region runs a Wander version that can sign and renew them.
// -------------------------------------------------------------------------------

package nomad

import (
	"fmt"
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
		s1, cleanup1 := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
		defer cleanup1()
		s2, cleanup2 := TestServer(t, func(c *Config) {
			c.BootstrapExpect = 0
			c.NumSchedulers = 0
			c.WanderVersion = "0.1.2"
		})
		defer cleanup2()
		TestJoin(t, s1, s2)
		testutil.WaitForLeader(t, s1.RPC)
		testutil.WaitForResult(func() (bool, error) {
			return len(s1.serf.Members()) == 2, fmt.Errorf("members: %d", len(s1.serf.Members()))
		}, func(err error) { must.NoError(t, err) })
		codec := rpcClient(t, s1)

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
		s1, cleanup1 := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
		defer cleanup1()
		s2, cleanup2 := TestServer(t, func(c *Config) {
			c.BootstrapExpect = 0
			c.NumSchedulers = 0
			c.WanderVersion = "0.2.3"
		})
		defer cleanup2()
		TestJoin(t, s1, s2)
		testutil.WaitForLeader(t, s1.RPC)
		testutil.WaitForResult(func() (bool, error) {
			return len(s1.serf.Members()) == 2, fmt.Errorf("members: %d", len(s1.serf.Members()))
		}, func(err error) { must.NoError(t, err) })
		codec := rpcClient(t, s1)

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
