// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-msgpack/codec"
	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/hashicorp/yamux"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/pool"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// A caller that fails authentication gets one reply and nothing after it
func TestStreamingRpc_FailedAuthenticationRepliesOnce(t *testing.T) {
	ci.Parallel(t)

	s, _, cleanup := TestACLServer(t, func(c *Config) {
		c.EnableEventBroker = true
	})
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	badToken := uuid.Generate()
	query := structs.QueryOptions{Region: s.Region(), AuthToken: badToken}

	testCases := []struct {
		method string
		req    any
	}{
		{method: "Operator.SnapshotSave", req: &structs.SnapshotSaveRequest{QueryOptions: query}},
		{method: "Operator.SnapshotRestore", req: &structs.SnapshotRestoreRequest{
			WriteRequest: structs.WriteRequest{Region: s.Region(), AuthToken: badToken},
		}},
		{method: "Event.Stream", req: &structs.EventStreamRequest{
			Topics:       map[structs.Topic][]string{"*": {"*"}},
			QueryOptions: query,
		}},
	}

	for _, tc := range testCases {
		t.Run(tc.method, func(t *testing.T) {
			handler, err := s.StreamingRpcHandler(tc.method)
			must.NoError(t, err)

			p1, p2 := net.Pipe()
			defer p1.Close()
			go handler(p2)

			must.NoError(t, p1.SetDeadline(time.Now().Add(5*time.Second)))
			must.NoError(t, codec.NewEncoder(p1, structs.MsgpackHandle).Encode(tc.req))

			decoder := codec.NewDecoder(p1, structs.MsgpackHandle)
			var first, second any
			must.NoError(t, decoder.Decode(&first))
			err = decoder.Decode(&second)
			must.ErrorIs(t, err, io.EOF, must.Sprintf("second reply: %v", second))
		})
	}
}

// testLeaderAndFollower starts a two server cluster
func testLeaderAndFollower(t *testing.T) (*Server, *Server) {
	t.Helper()

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 2
	})
	t.Cleanup(cleanupS1)
	s2, cleanupS2 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 2
	})
	t.Cleanup(cleanupS2)
	TestJoin(t, s1, s2)
	testutil.WaitForLeader(t, s1.RPC)
	testutil.WaitForLeader(t, s2.RPC)

	if s2.IsLeader() {
		return s2, s1
	}
	return s1, s2
}

// Only a caller holding the node's secret may have its connection used for
// requests to that node. The status change itself is still accepted, as the
// servers send it without a secret.
func TestNodeEndpoint_UpdateStatus_BindsOnlyWithSecret(t *testing.T) {
	ci.Parallel(t)

	leader, follower := testLeaderAndFollower(t)

	testCases := []struct {
		name  string
		token func(*structs.Node) string
		bound bool
	}{
		{name: "no secret", token: func(*structs.Node) string { return "" }},
		{name: "wrong secret", token: func(*structs.Node) string { return uuid.Generate() }},
		{name: "node secret", token: func(n *structs.Node) string { return n.SecretID }, bound: true},
	}

	for _, server := range []struct {
		name string
		srv  *Server
	}{{"leader", leader}, {"follower", follower}} {
		for _, tc := range testCases {
			t.Run(server.name+" "+tc.name, func(t *testing.T) {
				// Stored directly, so that nothing has bound a connection yet
				node := mock.Node()
				must.NoError(t, leader.fsm.State().UpsertNode(structs.MsgTypeTestSetup, 1000, node))
				must.NoError(t, follower.fsm.State().UpsertNode(structs.MsgTypeTestSetup, 1000, node))

				req := &structs.NodeUpdateStatusRequest{
					NodeID: node.ID,
					Status: structs.NodeStatusReady,
					WriteRequest: structs.WriteRequest{
						Region:    "global",
						AuthToken: tc.token(node),
					},
				}
				var resp structs.NodeUpdateResponse
				codec := rpcClient(t, server.srv)
				must.NoError(t, msgpackrpc.CallWithCodec(codec, "Node.UpdateStatus", req, &resp))

				_, bound := server.srv.getNodeConn(node.ID)
				must.Eq(t, tc.bound, bound)
			})
		}
	}
}

// A connection without a multiplexed session cannot be called back
func TestNodeRpc_NoSession(t *testing.T) {
	ci.Parallel(t)

	testCases := []struct {
		name string
		call func() error
	}{
		{name: "request", call: func() error {
			return NodeRpc(nil, "Allocations.Stats", &struct{}{}, &struct{}{})
		}},
		{name: "stream", call: func() error {
			_, err := NodeStreamingRpc(nil, "Agent.Monitor")
			return err
		}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			must.ErrorIs(t, tc.call(), structs.ErrNoNodeConn)
		})
	}
}

// A panic in a streaming handler closes its connection, not the server
func TestRPC_StreamingHandlerPanic(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	s.streamingRpcs.Register("Test.Panic", func(io.ReadWriteCloser) {
		panic("boom")
	})

	conn, err := net.DialTimeout("tcp", s.config.RPCAddr.String(), time.Second)
	must.NoError(t, err)
	defer conn.Close()
	must.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))

	_, err = conn.Write([]byte{byte(pool.RpcStreaming)})
	must.NoError(t, err)
	must.NoError(t, codec.NewEncoder(conn, structs.MsgpackHandle).Encode(
		structs.StreamingRpcHeader{Method: "Test.Panic"}))

	decoder := codec.NewDecoder(conn, structs.MsgpackHandle)
	var ack structs.StreamingRpcAck
	must.NoError(t, decoder.Decode(&ack))

	var next any
	err = decoder.Decode(&next)
	must.True(t, errors.Is(err, io.EOF), must.Sprintf("expected the connection to close: %v", err))

	// The server still answers
	var leader string
	must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, s), "Status.Leader",
		&structs.GenericRequest{QueryOptions: structs.QueryOptions{Region: "global"}}, &leader))
}

// The two connection modes no current agent dials are closed when refused,
// with or without anything else about the connection being wrong
func TestRPC_LegacyModes(t *testing.T) {
	ci.Parallel(t)

	testCases := []struct {
		name   string
		refuse bool
		mode   pool.RPCType
		served bool
	}{
		{name: "plain accepted", mode: pool.RpcNomad, served: true},
		{name: "multiplex accepted", mode: pool.RpcMultiplex, served: true},
		{name: "plain refused", refuse: true, mode: pool.RpcNomad},
		{name: "multiplex refused", refuse: true, mode: pool.RpcMultiplex},
		// The mode current agents dial, whose streams use the plain mode byte
		{name: "multiplex v2 with refusal", refuse: true, mode: pool.RpcMultiplexV2, served: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s, cleanup := TestServer(t, func(c *Config) {
				c.RPCRefuseLegacyModes = tc.refuse
			})
			defer cleanup()
			testutil.WaitForLeader(t, s.RPC)

			conn, err := net.DialTimeout("tcp", s.config.RPCAddr.String(), time.Second)
			must.NoError(t, err)
			defer conn.Close()
			must.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))

			_, err = conn.Write([]byte{byte(tc.mode)})
			must.NoError(t, err)

			stream := conn
			if tc.mode != pool.RpcNomad {
				session, err := yamux.Client(conn, yamux.DefaultConfig())
				must.NoError(t, err)
				defer session.Close()

				// A refused connection may already be closed here
				stream, err = session.Open()
				if !tc.served && err != nil {
					return
				}
				must.NoError(t, err)
				must.NoError(t, stream.SetDeadline(time.Now().Add(5*time.Second)))

				if tc.mode == pool.RpcMultiplexV2 {
					_, err = stream.Write([]byte{byte(pool.RpcNomad)})
					must.NoError(t, err)
				}
			}

			var leader string
			err = msgpackrpc.CallWithCodec(pool.NewClientCodec(stream), "Status.Leader",
				&structs.GenericRequest{QueryOptions: structs.QueryOptions{Region: "global"}}, &leader)
			if tc.served {
				must.NoError(t, err)
			} else {
				must.Error(t, err)
			}
		})
	}
}

// A follower caches a connection for a node only when the caller holds that
// node's secret, whatever the leader answers for a node it does not know
func TestNodeEndpoint_GetClientAllocs_BindsOnlyWithSecret(t *testing.T) {
	ci.Parallel(t)

	leader, follower := testLeaderAndFollower(t)

	testCases := []struct {
		name    string
		known   bool
		secret  func(*structs.Node) string
		bound   bool
		wantErr string
	}{
		{name: "unknown node without secret", secret: func(*structs.Node) string { return "" }},
		{name: "unknown node with a secret", secret: func(n *structs.Node) string { return n.SecretID }},
		{name: "known node", known: true, secret: func(n *structs.Node) string { return n.SecretID }, bound: true},
		{name: "known node wrong secret", known: true, secret: func(*structs.Node) string { return uuid.Generate() },
			wantErr: "node secret ID does not match"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			node := mock.Node()
			if tc.known {
				must.NoError(t, leader.fsm.State().UpsertNode(structs.MsgTypeTestSetup, 1000, node))
				must.NoError(t, follower.fsm.State().UpsertNode(structs.MsgTypeTestSetup, 1000, node))
			}

			req := &structs.NodeSpecificRequest{
				NodeID:       node.ID,
				SecretID:     tc.secret(node),
				QueryOptions: structs.QueryOptions{Region: "global"},
			}
			var resp structs.NodeClientAllocsResponse
			err := msgpackrpc.CallWithCodec(rpcClient(t, follower), "Node.GetClientAllocs", req, &resp)
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
			} else {
				must.NoError(t, err)
			}

			_, bound := follower.getNodeConn(node.ID)
			must.Eq(t, tc.bound, bound)
		})
	}
}

// A peer that has not logged in can trigger these warnings, so each is bounded
func TestRPC_CallerTriggeredWarningsAreBounded(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) {
		c.RPCRefuseLegacyModes = true
	})
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	logs := &testlog.Buffer{}
	s.logger.RegisterSink(hclog.NewSinkAdapter(&hclog.LoggerOptions{
		Level:  hclog.Warn,
		Output: logs,
	}))

	for range 3 {
		conn, err := net.DialTimeout("tcp", s.config.RPCAddr.String(), time.Second)
		must.NoError(t, err)
		must.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
		_, err = conn.Write([]byte{byte(pool.RpcNomad)})
		must.NoError(t, err)
		// The server logs before it closes
		_, err = conn.Read(make([]byte, 1))
		must.ErrorIs(t, err, io.EOF)
		must.NoError(t, conn.Close())
	}
	must.Eq(t, 1, strings.Count(logs.String(), "legacy RPC connection mode refused"))

	// The status update goes over a multiplexed connection, as the plain mode
	// is refused here
	node := mock.Node()
	must.NoError(t, s.fsm.State().UpsertNode(structs.MsgTypeTestSetup, 1000, node))
	connPool := pool.NewPool(testlog.HCLogger(t), time.Minute, 2, 0, nil)
	defer connPool.Shutdown()
	for range 3 {
		req := &structs.NodeUpdateStatusRequest{
			NodeID:       node.ID,
			Status:       structs.NodeStatusReady,
			WriteRequest: structs.WriteRequest{Region: "global"},
		}
		must.NoError(t, connPool.RPC("global", s.config.RPCAddr, "Node.UpdateStatus", req, &structs.NodeUpdateResponse{}))
	}
	must.Eq(t, 1, strings.Count(logs.String(), "node status update without the node secret"))
}

// Only the node itself, or the leader's own heartbeat expiry, takes a node
// out of service
func TestNodeUpdateStatus_WithoutSecret(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	connPool := pool.NewPool(testlog.HCLogger(t), time.Minute, 2, 0, nil)
	defer connPool.Shutdown()
	overNetwork := func(req *structs.NodeUpdateStatusRequest) error {
		return connPool.RPC("global", s.config.RPCAddr, "Node.UpdateStatus", req, &structs.NodeUpdateResponse{})
	}
	inProcess := func(req *structs.NodeUpdateStatusRequest) error {
		return s.RPC("Node.UpdateStatus", req, &structs.NodeUpdateResponse{})
	}

	tests := []struct {
		name       string
		status     string
		withSecret bool
		call       func(*structs.NodeUpdateStatusRequest) error
		refused    bool
	}{
		{name: "down over the network", status: structs.NodeStatusDown, call: overNetwork, refused: true},
		{name: "disconnected over the network", status: structs.NodeStatusDisconnected, call: overNetwork, refused: true},
		{name: "initializing over the network", status: structs.NodeStatusInit, call: overNetwork, refused: true},
		{name: "ready over the network", status: structs.NodeStatusReady, call: overNetwork},
		{name: "down with the secret", status: structs.NodeStatusDown, withSecret: true, call: overNetwork},
		{name: "down in process", status: structs.NodeStatusDown, call: inProcess},
		{name: "disconnected in process", status: structs.NodeStatusDisconnected, call: inProcess},
	}
	for i, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			node := mock.Node()
			must.NoError(t, s.fsm.State().UpsertNode(structs.MsgTypeTestSetup, uint64(1000+i), node))

			req := &structs.NodeUpdateStatusRequest{
				NodeID:       node.ID,
				Status:       test.status,
				WriteRequest: structs.WriteRequest{Region: "global"},
			}
			if test.withSecret {
				req.AuthToken = node.SecretID
			}
			err := test.call(req)

			got, lookupErr := s.fsm.State().NodeByID(nil, node.ID)
			must.NoError(t, lookupErr)
			if test.refused {
				must.ErrorContains(t, err, structs.ErrPermissionDenied.Error())
				must.Eq(t, node.Status, got.Status)
				return
			}
			must.NoError(t, err)
			must.Eq(t, test.status, got.Status)
		})
	}
}
