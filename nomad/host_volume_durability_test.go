// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"fmt"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// readHostVolume reads one volume through the HostVolume.Get RPC of s.
func readHostVolume(t *testing.T, s *Server, id string) *structs.DynamicHostVolume {
	t.Helper()
	var resp structs.HostVolumeGetResponse
	must.NoError(t, s.RPC("HostVolume.Get", &structs.HostVolumeGetRequest{
		ID:           id,
		QueryOptions: structs.QueryOptions{Region: "global", Namespace: structs.DefaultNamespace},
	}, &resp))
	return resp.Volume
}

// writeReadyVolume takes a volume through Raft as the create path does:
// pending on a node, then the ready outcome. A pending volume with a current
// modify time is only retried by the leader's reconciler, and a retry against
// a node that does not exist fails transiently and changes nothing, so the
// outcome always applies. A ready volume is then left alone.
func writeReadyVolume(t *testing.T, s *Server) {
	t.Helper()
	vol := dhvFSMVolume("volume-a")
	vol.State = structs.DynamicHostVolumeStatePending
	vol.NodeID, vol.NodePool = "00000000-0000-0000-0000-00000000000b", "default"
	now := time.Now().UnixNano()
	vol.CreateTime, vol.ModifyTime = now, now
	_, _, err := s.dynamicHostVolumeRaftApply(structs.DynamicHostVolumeUpsertRequestType, &structs.DynamicHostVolumeUpsertRequest{
		WriteRequest: structs.WriteRequest{Region: "global"},
		Volumes:      []*structs.DynamicHostVolume{vol},
	})
	must.NoError(t, err)
	_, _, err = s.dynamicHostVolumeRaftApply(structs.DynamicHostVolumeOutcomeRequestType, &structs.DynamicHostVolumeOutcomeRequest{
		Key:   structs.DynamicHostVolumeKey{Namespace: structs.DefaultNamespace, ID: "volume-a"},
		State: structs.DynamicHostVolumeStateReady, HostPath: "/synthetic/volume-a", CapacityBytes: 10,
		ModifyTime: now, WriteRequest: structs.WriteRequest{Region: "global"},
	})
	must.NoError(t, err)
}

// sameRecord checks that a record read later is the one that was written.
func sameRecord(t *testing.T, want, got *structs.DynamicHostVolume) {
	t.Helper()
	must.NotNil(t, got)
	must.Eq(t, want.ID, got.ID)
	must.Eq(t, want.Name, got.Name)
	must.Eq(t, want.Namespace, got.Namespace)
	must.Eq(t, want.NodeID, got.NodeID)
	must.Eq(t, want.State, got.State)
	must.Eq(t, want.HostPath, got.HostPath)
	must.Eq(t, want.CreateIndex, got.CreateIndex)
	must.Eq(t, want.ModifyIndex, got.ModifyIndex)
}

// A volume record written through Raft is read back by ID, unchanged, from
// the servers that remain after the leader leaves.
func TestHostVolume_ReadAfterLeaderChange(t *testing.T) {
	ci.Parallel(t)

	var servers []*Server
	for range 3 {
		s, cleanup := TestServer(t, func(c *Config) { c.BootstrapExpect = 3 })
		defer cleanup()
		servers = append(servers, s)
	}
	TestJoin(t, servers...)
	for _, s := range servers {
		testutil.WaitForResult(func() (bool, error) {
			peers, _ := s.numPeers()
			return peers == 3, fmt.Errorf("peers: %d", peers)
		}, func(err error) { must.NoError(t, err) })
	}
	leader := waitForStableLeadership(t, servers)

	writeReadyVolume(t, leader)
	written := readHostVolume(t, leader, "volume-a")
	must.NotNil(t, written)
	must.Eq(t, structs.DynamicHostVolumeStateReady, written.State)

	var rest []*Server
	for _, s := range servers {
		if s != leader {
			rest = append(rest, s)
		}
	}
	must.NoError(t, leader.Leave())
	must.NoError(t, leader.Shutdown())
	newLeader := waitForStableLeadership(t, rest)
	must.NotEq(t, leader, newLeader)

	for _, s := range rest {
		testutil.WaitForResult(func() (bool, error) {
			got, err := s.State().DynamicHostVolumeByID(nil, structs.DefaultNamespace, "volume-a")
			return err == nil && got != nil, fmt.Errorf("volume-a not on %s: %v", s.config.NodeName, err)
		}, func(err error) { must.NoError(t, err) })
		sameRecord(t, written, readHostVolume(t, s, "volume-a"))
	}
}

// A volume record written through Raft is read back by ID, unchanged, after
// the server restarts from its data directory.
func TestHostVolume_ReadAfterRestart(t *testing.T) {
	ci.Parallel(t)

	dir := t.TempDir()
	s1, cleanup1 := TestServer(t, func(c *Config) {
		c.NodeName = "dhv-restart"
		c.NumSchedulers = 0
		c.DevMode = false
		c.DataDir = dir
	})
	testutil.WaitForLeader(t, s1.RPC)
	nodeID := s1.GetConfig().NodeID

	writeReadyVolume(t, s1)
	written := readHostVolume(t, s1, "volume-a")
	must.NotNil(t, written)
	cleanup1()

	s2, cleanup2 := TestServer(t, func(c *Config) {
		c.NodeID = nodeID
		c.NodeName = "dhv-restart"
		c.NumSchedulers = 0
		c.DevMode = false
		c.DataDir = dir
	})
	defer cleanup2()
	testutil.WaitForLeader(t, s2.RPC)
	testutil.WaitForResult(func() (bool, error) {
		got, err := s2.State().DynamicHostVolumeByID(nil, structs.DefaultNamespace, "volume-a")
		return err == nil && got != nil, fmt.Errorf("volume-a not restored: %v", err)
	}, func(err error) { must.NoError(t, err) })
	sameRecord(t, written, readHostVolume(t, s2, "volume-a"))
}
