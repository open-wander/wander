// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pool

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/shoenig/test/must"
)

func newTestPool(t *testing.T) *ConnPool {
	l := testlog.HCLogger(t)
	p := NewPool(l, 1*time.Minute, 10, 0, nil)
	return p
}

// TestConnPool_DialTimeout makes pools with each kind of dial timeout and
// dials a listening address. Zero and negative timeouts must give the
// default, and a timeout too short to connect must fail the dial with a
// timeout error.
func TestConnPool_DialTimeout(t *testing.T) {
	ci.Parallel(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must.NoError(t, err)
	defer func() { _ = ln.Close() }()

	cases := []struct {
		name    string
		timeout time.Duration
		exp     time.Duration
		timeOut bool
	}{
		{name: "zero", exp: DefaultDialTimeout},
		{name: "negative", timeout: -5 * time.Second, exp: DefaultDialTimeout},
		{name: "set", timeout: 3 * time.Second, exp: 3 * time.Second},
		{name: "too short", timeout: time.Nanosecond, exp: time.Nanosecond, timeOut: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPool(testlog.HCLogger(t), time.Minute, 10, tc.timeout, nil)
			defer func() { _ = p.Shutdown() }()
			must.Eq(t, tc.exp, p.DialTimeout())

			conn, err := p.getNewConn("global", ln.Addr())
			if tc.timeOut {
				netErr, ok := errors.AsType[net.Error](err)
				must.True(t, ok, must.Sprintf("want a net.Error, got %v", err))
				must.True(t, netErr.Timeout())
				return
			}
			must.NoError(t, err)
			_ = conn.session.Close()
		})
	}
}

func TestConnPool_ConnListener(t *testing.T) {
	ports := ci.PortAllocator.Grab(1)
	addrStr := fmt.Sprintf("127.0.0.1:%d", ports[0])
	addr, err := net.ResolveTCPAddr("tcp", addrStr)
	must.NoError(t, err)

	exitCh := make(chan struct{})
	defer close(exitCh)
	go func() {
		ln, listenErr := net.Listen("tcp", addrStr)
		must.NoError(t, listenErr)
		defer func() { _ = ln.Close() }()
		conn, _ := ln.Accept()
		defer func() { _ = conn.Close() }()
		<-exitCh
	}()

	time.Sleep(100 * time.Millisecond)

	// Create a test pool
	pool := newTestPool(t)

	// Setup a listener
	c := make(chan *Conn, 1)
	pool.SetConnListener(c)

	// Make an RPC
	_, err = pool.acquire("test", addr)
	must.NoError(t, err)

	// Assert we get a connection.
	select {
	case <-c:
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("timeout")
	}

	// Test that the channel is closed when the pool shuts down.
	err = pool.Shutdown()
	must.NoError(t, err)

	_, ok := <-c
	must.False(t, ok)
}

func TestConnPool_ReloadTLSWhileDialling(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must.NoError(t, err)
	defer func() { _ = ln.Close() }()

	p := newTestPool(t)
	defer func() { _ = p.Shutdown() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		p.ReloadTLS(nil)
	}()

	conn, err := p.getNewConn("global", ln.Addr())
	must.NoError(t, err)
	_ = conn.session.Close()
	<-done
}
