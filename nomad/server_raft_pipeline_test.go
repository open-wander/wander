// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// followerStream accepts the connections a server's Raft layer dials,
// consuming the byte that selects Raft on the shared RPC port.
type followerStream struct{ net.Listener }

func (f followerStream) Accept() (net.Conn, error) {
	conn, err := f.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func (f followerStream) Dial(address raft.ServerAddress, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("tcp", string(address), timeout)
}

// startRejectingFollower runs a Raft peer which answers slowly, so that the
// leader has further requests queued behind the one being answered, and which
// rejects one of them. It closes rejected once it has done so.
func startRejectingFollower(t *testing.T) (raft.ServerAddress, <-chan struct{}) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must.NoError(t, err)
	trans := raft.NewNetworkTransport(followerStream{ln}, 3, time.Second, io.Discard)

	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		_ = trans.Close()
		_ = ln.Close()
	})

	rejected := make(chan struct{})
	go func() {
		// Enough accepted batches for the leader to be replicating steadily.
		const rejectAt = 10
		batches := 0
		for {
			select {
			case <-stop:
				return
			case rpc := <-trans.Consumer():
				req, ok := rpc.Command.(*raft.AppendEntriesRequest)
				if !ok {
					rpc.Respond(nil, raft.ErrUnsupportedProtocol)
					continue
				}
				resp := &raft.AppendEntriesResponse{
					RPCHeader: raft.RPCHeader{ProtocolVersion: req.ProtocolVersion},
					Term:      req.Term,
					LastLog:   req.PrevLogEntry + uint64(len(req.Entries)),
					Success:   true,
				}
				if len(req.Entries) == 0 {
					rpc.Respond(resp, nil)
					continue
				}
				batches++
				reject := batches == rejectAt
				time.AfterFunc(20*time.Millisecond, func() {
					if reject {
						resp.Success = false
						resp.NoRetryBackoff = true
						defer close(rejected)
					}
					rpc.Respond(resp, nil)
				})
			}
		}
	}()

	return raft.ServerAddress(ln.Addr().String()), rejected
}

// A follower rejecting entries while more are queued for it must not leave a
// replication goroutine behind that server shutdown then waits on for ever.
func TestServer_Shutdown_AfterRejectedReplication(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) {
		c.RaftTimeout = 5 * time.Second
		// The peer is not a gossip member, so autopilot would remove it.
		c.AutopilotConfig.CleanupDeadServers = false
	})
	// Cleanup would block behind a hung shutdown, so skip it after a failure.
	defer func() {
		if !t.Failed() {
			cleanup()
		}
	}()
	testutil.WaitForLeader(t, s.RPC)

	addr, rejected := startRejectingFollower(t)
	must.NoError(t, s.raft.AddNonvoter("rejecting", addr, 0, 0).Error())

	// Keep new entries arriving so that there is always more to send.
	stop := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				s.raft.Barrier(time.Second)
			}
		}
	}()

	select {
	case <-rejected:
	case <-time.After(10 * time.Second):
		t.Error("follower never received enough entries")
	}
	// Give the leader time to act on the rejection while entries still arrive.
	time.Sleep(200 * time.Millisecond)
	close(stop)
	<-stopped

	shutdownWithin(t, 5*time.Second, func() { must.NoError(t, s.Shutdown()) })
}
