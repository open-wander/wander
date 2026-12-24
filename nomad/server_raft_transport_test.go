// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"fmt"
	"testing"

	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// The library's pipelined replication can deadlock and then stalls server
// shutdown, so the server's transport must refuse to pipeline.
func TestServer_RaftTransport_NoPipelining(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, nil)
	defer cleanup()

	pipeline, err := s.raftTransport.AppendEntriesPipeline(
		s.config.RaftConfig.LocalID, s.raftTransport.LocalAddr())
	if pipeline != nil {
		_ = pipeline.Close()
	}
	must.ErrorIs(t, err, raft.ErrPipelineReplicationNotSupported)
}

// Writes reach every follower without pipelining, including one which was
// stopped while they were made.
func TestServer_Raft_ReplicationAndFollowerCatchUp(t *testing.T) {
	ci.Parallel(t)

	// A restarted server needs the same identity, data and addresses.
	var configs []*Config
	var servers []*Server
	for range 3 {
		s, cleanup := TestServer(t, func(c *Config) {
			c.BootstrapExpect = 3
			c.DevMode = false
			c.NumSchedulers = 0
		})
		defer cleanup()
		servers = append(servers, s)
		configs = append(configs, s.GetConfig())
	}
	TestJoin(t, servers...)
	leader := waitForStableLeadership(t, servers)

	write := func() string {
		t.Helper()
		ns := mock.Namespace()
		req := &structs.NamespaceUpsertRequest{
			Namespaces:   []*structs.Namespace{ns},
			WriteRequest: structs.WriteRequest{Region: "global"},
		}
		var resp structs.GenericResponse
		must.NoError(t, leader.RPC("Namespace.UpsertNamespaces", req, &resp))
		return ns.Name
	}
	waitForNamespace := func(s *Server, name string) {
		t.Helper()
		testutil.WaitForResult(func() (bool, error) {
			got, err := s.State().NamespaceByName(nil, name)
			return err == nil && got != nil, fmt.Errorf("namespace not on %s: %v", s.config.NodeName, err)
		}, func(err error) { must.NoError(t, err) })
	}

	var followers []int
	for i, s := range servers {
		if s != leader {
			followers = append(followers, i)
		}
	}

	before := write()
	for _, i := range followers {
		waitForNamespace(servers[i], before)
	}

	stopped := followers[0]
	must.NoError(t, servers[stopped].Shutdown())
	missed := write()
	waitForNamespace(servers[followers[1]], missed)

	restarted, cleanup := TestServer(t, func(c *Config) {
		old := configs[stopped]
		c.BootstrapExpect = 3
		c.DevMode = false
		c.NumSchedulers = 0
		c.NodeID = old.NodeID
		c.NodeName = old.NodeName
		c.DataDir = old.DataDir
		c.RPCAddr = old.RPCAddr
		c.SerfConfig.MemberlistConfig.BindPort = old.SerfConfig.MemberlistConfig.BindPort
	})
	defer cleanup()
	TestJoin(t, leader, restarted)

	waitForNamespace(restarted, missed)
}
