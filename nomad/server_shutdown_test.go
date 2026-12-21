// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"net"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// shutdownWithin runs fn and fails the test, after dumping every goroutine
// stack, if it has not returned within the limit. The dump names the call that
// blocked.
func shutdownWithin(t *testing.T, limit time.Duration, fn func()) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()

	select {
	case <-done:
	case <-time.After(limit):
		t.Logf("goroutine dump:\n%s", goroutineDump())
		t.Fatalf("shutdown did not return within %s", limit)
	}
}

// TestServer_Shutdown_AfterLeadershipLoss is a regression guard that a server
// which lost leadership because it could no longer reach a quorum shuts down
// within a bound. It passes on code without the consul ACL Stop change, so it
// does not reproduce the consul ACL deadlock; that is covered at component
// level in consul_test.go.
func TestServer_Shutdown_AfterLeadershipLoss(t *testing.T) {
	ci.Parallel(t)

	var servers []*Server
	for range 3 {
		s, cleanup := TestServer(t, func(c *Config) { c.BootstrapExpect = 3 })
		defer cleanup()
		servers = append(servers, s)
	}
	TestJoin(t, servers...)
	testutil.WaitForLeaders(t, servers[0].RPC, servers[1].RPC, servers[2].RPC)

	var old *Server
	for _, s := range servers {
		if s.IsLeader() {
			old = s
		}
	}
	must.NotNil(t, old)

	for _, s := range servers {
		if s != old {
			must.NoError(t, s.Shutdown())
		}
	}

	testutil.WaitForResultUntil(30*time.Second, func() (bool, error) {
		return !old.IsLeader(), nil
	}, func(err error) {
		t.Fatalf("server never stepped down")
	})

	shutdownWithin(t, 30*time.Second, func() { must.NoError(t, old.Shutdown()) })
}

// stalledPeer accepts connections and never reads or writes, standing in for a
// Raft peer that is wedged or restarting while the leader has an RPC to it in
// flight.
type stalledPeer struct {
	ln       net.Listener
	mu       sync.Mutex
	conns    []net.Conn
	accepted chan struct{}
}

func newStalledPeer(t *testing.T) *stalledPeer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must.NoError(t, err)
	p := &stalledPeer{ln: ln, accepted: make(chan struct{}, 16)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			p.conns = append(p.conns, c)
			p.mu.Unlock()
			select {
			case p.accepted <- struct{}{}:
			default:
			}
		}
	}()
	return p
}

func (p *stalledPeer) close() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
}

// goroutineDump returns the stacks of every goroutine, for failure messages.
func goroutineDump() string {
	var sb strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&sb, 2)
	return sb.String()
}

// A Raft RPC that is in flight to an unresponsive peer must not hold up server
// shutdown for as long as the Raft network timeout. In the field that timeout
// is scaled by snapshot size for InstallSnapshot and absent for a TLS
// handshake, so the wait is far longer than the 10s default.
func TestServer_Shutdown_StalledRaftPeer(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 1
		c.RaftTimeout = time.Minute
	})
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	peer := newStalledPeer(t)
	defer peer.close()

	err := s.raft.AddNonvoter(raft.ServerID("stalled"), raft.ServerAddress(peer.ln.Addr().String()), 0, 0).Error()
	must.NoError(t, err)

	// Wait until the leader has an RPC in flight to the stalled peer.
	select {
	case <-peer.accepted:
	case <-time.After(10 * time.Second):
		t.Fatal("leader never dialled the stalled peer")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Shutdown()
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Logf("goroutine dump:\n%s", goroutineDump())
		peer.close() // release the stuck RPC so the test can clean up
		<-done
		t.Fatal("server shutdown did not finish while a raft RPC was in flight to an unresponsive peer")
	}
}
