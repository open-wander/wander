// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"os"
	"runtime/pprof"
	"testing"
	"time"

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
		_ = pprof.Lookup("goroutine").WriteTo(os.Stderr, 2)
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
