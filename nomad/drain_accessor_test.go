// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"maps"
	"testing"
	"time"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// noWanderVersionTag stands for a server that advertises no Wander version.
const noWanderVersionTag = "none"

// setDrainPeerVersion makes the server advertise v, or no Wander version at all.
func setDrainPeerVersion(t *testing.T, s *Server, v string) {
	t.Helper()
	if v != noWanderVersionTag {
		advertiseWanderVersion(t, s, v)
		return
	}
	tags := maps.Clone(s.serf.LocalMember().Tags)
	delete(tags, wanderVersionTag)
	must.NoError(t, s.serf.SetTags(tags))
}

type drainEnv struct {
	s    *Server
	root *structs.ACLToken // nil when ACLs are off
	node *structs.Node
}

func newDrainEnv(t *testing.T, acl bool, peerVersion string) *drainEnv {
	t.Helper()
	e := &drainEnv{node: mock.Node()}
	cfg := func(c *Config) { c.NumSchedulers = 0 }
	var cleanup func()
	if acl {
		e.s, e.root, cleanup = TestACLServer(t, cfg)
	} else {
		e.s, cleanup = TestServer(t, cfg)
	}
	t.Cleanup(cleanup)
	testutil.WaitForLeader(t, e.s.RPC)
	setDrainPeerVersion(t, e.s, peerVersion)

	// A finished drain would rewrite the node while the test reads it
	e.s.nodeDrainer.SetEnabled(false, nil)

	req := &structs.NodeRegisterRequest{
		Node:         e.node.Copy(),
		WriteRequest: structs.WriteRequest{Region: "global"},
	}
	if e.root != nil {
		req.AuthToken = e.root.SecretID
	}
	var resp structs.NodeUpdateResponse
	must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, e.s), "Node.Register", req, &resp))
	return e
}

func drainRequest(nodeID, token string) *structs.NodeUpdateDrainRequest {
	return &structs.NodeUpdateDrainRequest{
		NodeID:        nodeID,
		DrainStrategy: &structs.DrainStrategy{DrainSpec: structs.DrainSpec{Deadline: time.Hour}},
		WriteRequest:  structs.WriteRequest{Region: "global", AuthToken: token},
	}
}

func drainEntries(t *testing.T, s *Server) []structs.NodeUpdateDrainRequest {
	t.Helper()
	var out []structs.NodeUpdateDrainRequest
	for _, log := range raftCommands(t, s) {
		if structs.MessageType(log.Data[0]) != structs.NodeUpdateDrainRequestType {
			continue
		}
		var req structs.NodeUpdateDrainRequest
		must.NoError(t, structs.Decode(log.Data[1:], &req))
		out = append(out, req)
	}
	return out
}

// mustNotBeLogged fails if secret is in any Raft entry other than those that
// store it: a node registration or the ACL bootstrap.
func mustNotBeLogged(t *testing.T, s *Server, secret string) {
	t.Helper()
	for _, log := range raftCommands(t, s) {
		switch structs.MessageType(log.Data[0]) {
		case structs.NodeRegisterRequestType, structs.ACLTokenBootstrapRequestType:
			continue
		}
		must.False(t, bytes.Contains(log.Data, []byte(secret)),
			must.Sprintf("value in raft entry %d of type %d", log.Index, log.Data[0]))
	}
}

func lastDrainAccessor(t *testing.T, s *Server, nodeID string) string {
	t.Helper()
	node, err := s.fsm.State().NodeByID(nil, nodeID)
	must.NoError(t, err)
	must.NotNil(t, node)
	must.NotNil(t, node.LastDrain)
	return node.LastDrain.AccessorID
}

func TestClientEndpoint_UpdateDrain_Accessor(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name        string
		acl         bool
		nodeSecret  bool
		peerVersion string
		wantInLog   bool
	}{
		{name: "acl token", acl: true, peerVersion: "0.3.1"},
		{name: "node secret", acl: true, nodeSecret: true, peerVersion: "0.3.1"},
		{name: "node secret with ACLs off", nodeSecret: true, peerVersion: "0.3.1"},
		{name: "acl token, older release", acl: true, peerVersion: "0.2.3", wantInLog: true},
		{name: "node secret, older release", nodeSecret: true, peerVersion: "0.2.3", wantInLog: true},
		{name: "acl token, earlier development build", acl: true, peerVersion: "0.3.0-dev", wantInLog: true},
		{name: "node secret, earlier development build", acl: true, nodeSecret: true, peerVersion: "0.3.0-dev", wantInLog: true},
		{name: "acl token, no version tag", acl: true, peerVersion: noWanderVersionTag, wantInLog: true},
		{name: "node secret, no version tag", nodeSecret: true, peerVersion: noWanderVersionTag, wantInLog: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			e := newDrainEnv(t, tc.acl, tc.peerVersion)

			secret, accessor := e.node.SecretID, e.node.ID
			if !tc.nodeSecret {
				secret, accessor = e.root.SecretID, e.root.AccessorID
			}

			var resp structs.NodeDrainUpdateResponse
			must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, e.s), "Node.UpdateDrain",
				drainRequest(e.node.ID, secret), &resp))

			must.Eq(t, accessor, lastDrainAccessor(t, e.s, e.node.ID))
			entries := drainEntries(t, e.s)
			must.Len(t, 1, entries)
			if tc.wantInLog {
				must.Eq(t, secret, entries[0].AuthToken)
				must.Eq(t, "", entries[0].AccessorID)
				return
			}
			must.Eq(t, "", entries[0].AuthToken)
			must.Eq(t, accessor, entries[0].AccessorID)
			mustNotBeLogged(t, e.s, secret)
		})
	}
}

func TestClientEndpoint_UpdateDrain_ForgedAccessor(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name        string
		acl         bool
		peerVersion string
	}{
		{name: "acl token, accessor written", acl: true, peerVersion: "0.3.1"},
		{name: "acl token, token written", acl: true, peerVersion: "0.2.3"},
		{name: "anonymous, accessor written", peerVersion: "0.3.1"},
		{name: "anonymous, token written", peerVersion: "0.2.3"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			e := newDrainEnv(t, tc.acl, tc.peerVersion)

			var secret, accessor string
			if e.root != nil {
				secret, accessor = e.root.SecretID, e.root.AccessorID
			}
			forged := uuid.Generate()
			req := drainRequest(e.node.ID, secret)
			req.AccessorID = forged

			var resp structs.NodeDrainUpdateResponse
			must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, e.s), "Node.UpdateDrain", req, &resp))

			must.Eq(t, accessor, lastDrainAccessor(t, e.s, e.node.ID))
			must.Len(t, 1, drainEntries(t, e.s))
			mustNotBeLogged(t, e.s, forged)
		})
	}
}

func TestClientEndpoint_UpdateDrain_UnknownToken(t *testing.T) {
	ci.Parallel(t)

	for _, peerVersion := range []string{"0.3.1", "0.2.3"} {
		t.Run(peerVersion, func(t *testing.T) {
			ci.Parallel(t)
			e := newDrainEnv(t, false, peerVersion)

			var resp structs.NodeDrainUpdateResponse
			err := msgpackrpc.CallWithCodec(rpcClient(t, e.s), "Node.UpdateDrain",
				drainRequest(e.node.ID, uuid.Generate()), &resp)
			must.ErrorContains(t, err, "token did not exist during node drain update")

			node, err := e.s.fsm.State().NodeByID(nil, e.node.ID)
			must.NoError(t, err)
			must.Nil(t, node.DrainStrategy)
		})
	}
}

func TestClientEndpoint_UpdateDrain_AccessorForwarded(t *testing.T) {
	ci.Parallel(t)

	for _, acl := range []bool{true, false} {
		name := "node secret with ACLs off"
		if acl {
			name = "acl token"
		}
		t.Run(name, func(t *testing.T) {
			ci.Parallel(t)
			cfg := func(c *Config) {
				c.NumSchedulers = 0
				c.BootstrapExpect = 2
				c.ACLEnabled = acl
			}
			s1, cleanupS1 := TestServer(t, cfg)
			defer cleanupS1()
			s2, cleanupS2 := TestServer(t, cfg)
			defer cleanupS2()
			TestJoin(t, s1, s2)
			testutil.WaitForLeader(t, s1.RPC)
			testutil.WaitForLeader(t, s2.RPC)
			setDrainPeerVersion(t, s1, "0.3.1")
			setDrainPeerVersion(t, s2, "0.3.1")

			leader, follower := s1, s2
			testutil.WaitForResult(func() (bool, error) {
				if s2.IsLeader() {
					leader, follower = s2, s1
				}
				return leader.IsLeader() && ServersMeetMinimumWanderVersion(leader.serf.Members(),
					leader.Region(), minWanderVersionDrainAccessor), nil
			}, func(error) {
				t.Fatal("servers did not advertise the new version")
			})
			leader.nodeDrainer.SetEnabled(false, nil)
			codec := rpcClient(t, follower)

			var root structs.ACLToken
			if acl {
				var resp structs.ACLTokenUpsertResponse
				must.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.Bootstrap",
					&structs.ACLTokenBootstrapRequest{WriteRequest: structs.WriteRequest{Region: "global"}}, &resp))
				root = *resp.Tokens[0]
			}
			node := mock.Node()
			var regResp structs.NodeUpdateResponse
			must.NoError(t, msgpackrpc.CallWithCodec(codec, "Node.Register", &structs.NodeRegisterRequest{
				Node:         node.Copy(),
				WriteRequest: structs.WriteRequest{Region: "global", AuthToken: root.SecretID},
			}, &regResp))

			secret, accessor := node.SecretID, node.ID
			if acl {
				secret, accessor = root.SecretID, root.AccessorID
			}

			// The follower authenticates against its own copy of the state
			testutil.WaitForResult(func() (bool, error) {
				index, err := follower.fsm.State().LatestIndex()
				return index >= regResp.Index, err
			}, func(err error) {
				t.Fatalf("follower did not catch up: %v", err)
			})

			var resp structs.NodeDrainUpdateResponse
			must.NoError(t, msgpackrpc.CallWithCodec(codec, "Node.UpdateDrain",
				drainRequest(node.ID, secret), &resp))

			must.Eq(t, accessor, lastDrainAccessor(t, leader, node.ID))
			mustNotBeLogged(t, leader, secret)
		})
	}
}

// drainFSM returns an FSM that holds the node and the token.
func drainFSM(t *testing.T, node *structs.Node, token *structs.ACLToken) *nomadFSM {
	t.Helper()
	fsm := testFSM(t)
	must.NoError(t, fsm.State().UpsertNode(structs.MsgTypeTestSetup, 10, node.Copy()))
	must.NoError(t, fsm.State().UpsertACLTokens(structs.MsgTypeTestSetup, 11, []*structs.ACLToken{token.Copy()}))
	return fsm
}

// applyDrain applies the request as it stands, as a log entry would be.
func applyDrain(t *testing.T, fsm *nomadFSM, req *structs.NodeUpdateDrainRequest) any {
	t.Helper()
	buf, err := structs.Encode(structs.NodeUpdateDrainRequestType, req)
	must.NoError(t, err)
	log := makeLog(buf)
	log.Index = 20
	return fsm.Apply(log)
}

func TestFSM_UpdateNodeDrain_Accessor(t *testing.T) {
	ci.Parallel(t)

	node := mock.Node()
	token := mock.ACLToken()

	cases := []struct {
		name       string
		authToken  string
		accessorID string
		want       string
		wantErr    string
	}{
		{name: "token", authToken: token.SecretID, want: token.AccessorID},
		{name: "node secret", authToken: node.SecretID, want: node.ID},
		{name: "accessor only", accessorID: token.AccessorID, want: token.AccessorID},
		{name: "neither"},
		{name: "token takes precedence", authToken: token.SecretID, accessorID: "other", want: token.AccessorID},
		{name: "unknown token", authToken: uuid.Generate(), wantErr: "token did not exist during node drain update"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			fsm := drainFSM(t, node, token)

			req := drainRequest(node.ID, tc.authToken)
			req.AccessorID = tc.accessorID
			resp := applyDrain(t, fsm, req)

			got, err := fsm.State().NodeByID(nil, node.ID)
			must.NoError(t, err)
			if tc.wantErr != "" {
				respErr, ok := resp.(error)
				must.True(t, ok)
				must.EqError(t, respErr, tc.wantErr)
				must.Nil(t, got.DrainStrategy)
				return
			}
			must.Nil(t, resp)
			must.NotNil(t, got.LastDrain)
			must.Eq(t, tc.want, got.LastDrain.AccessorID)
		})
	}
}

func TestFSM_UpdateNodeDrain_AccessorMatchesToken(t *testing.T) {
	ci.Parallel(t)

	node := mock.Node()
	token := mock.ACLToken()
	byToken := drainRequest(node.ID, token.SecretID)
	byToken.UpdatedAt = time.Now().Unix()
	byToken.NodeEvent = structs.NewNodeEvent().SetSubsystem(structs.NodeEventSubsystemDrain).SetMessage("drain")
	byAccessor := *byToken
	byAccessor.AuthToken, byAccessor.AccessorID = "", token.AccessorID

	var got []*structs.Node
	for _, req := range []*structs.NodeUpdateDrainRequest{byToken, &byAccessor} {
		fsm := drainFSM(t, node, token)
		must.Nil(t, applyDrain(t, fsm, req))
		out, err := fsm.State().NodeByID(nil, node.ID)
		must.NoError(t, err)
		got = append(got, out)
	}
	must.Eq(t, got[0], got[1])
}

func TestFSM_UpdateNodeDrain_TokenDeleted(t *testing.T) {
	ci.Parallel(t)

	node := mock.Node()
	token := mock.ACLToken()
	fsm := drainFSM(t, node, token)
	must.NoError(t, fsm.State().DeleteACLTokens(structs.MsgTypeTestSetup, 12, []string{token.AccessorID}))

	req := drainRequest(node.ID, "")
	req.AccessorID = token.AccessorID
	must.Nil(t, applyDrain(t, fsm, req))

	got, err := fsm.State().NodeByID(nil, node.ID)
	must.NoError(t, err)
	must.NotNil(t, got.LastDrain)
	must.Eq(t, token.AccessorID, got.LastDrain.AccessorID)
}
