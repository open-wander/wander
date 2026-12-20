// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/helper/pool"
	"github.com/open-wander/wander/helper/tlsutil"
)

// RaftLayer implements the raft.StreamLayer interface,
// so that we can use a single RPC layer for Raft and Nomad
type RaftLayer struct {
	// Addr is the listener address to return
	addr net.Addr

	// connCh is used to accept connections
	connCh chan net.Conn

	// TLS wrapper
	tlsWrap     tlsutil.Wrapper
	tlsWrapLock sync.RWMutex

	// Tracks if we are closed
	closed    bool
	closeCh   chan struct{}
	closeLock sync.Mutex

	// conns holds every live Raft connection, inbound and outbound. Raft's
	// transport does not close a connection that an RPC is using, and
	// raft.Shutdown waits for those RPCs, so closing the layer has to close
	// them to let a server stop while a peer is unresponsive.
	connsLock sync.Mutex
	conns     map[*trackedConn]struct{}
}

// trackedConn removes itself from its RaftLayer when closed.
type trackedConn struct {
	net.Conn
	layer     *RaftLayer
	closeOnce sync.Once
}

func (c *trackedConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.layer.connsLock.Lock()
		delete(c.layer.conns, c)
		c.layer.connsLock.Unlock()
		err = c.Conn.Close()
	})
	return err
}

// track registers conn with the layer. It returns false, having closed conn,
// if the layer is already closed.
func (l *RaftLayer) track(conn net.Conn) (net.Conn, bool) {
	tc := &trackedConn{Conn: conn, layer: l}

	l.connsLock.Lock()
	defer l.connsLock.Unlock()

	select {
	case <-l.closeCh:
		_ = conn.Close()
		return nil, false
	default:
	}
	l.conns[tc] = struct{}{}
	return tc, true
}

// NewRaftLayer is used to initialize a new RaftLayer which can
// be used as a StreamLayer for Raft. If a tlsConfig is provided,
// then the connection will use TLS.
func NewRaftLayer(addr net.Addr, tlsWrap tlsutil.Wrapper) *RaftLayer {
	layer := &RaftLayer{
		addr:    addr,
		connCh:  make(chan net.Conn),
		tlsWrap: tlsWrap,
		closeCh: make(chan struct{}),
		conns:   make(map[*trackedConn]struct{}),
	}
	return layer
}

// Handoff is used to hand off a connection to the
// RaftLayer. This allows it to be Accept()'ed
func (l *RaftLayer) Handoff(ctx context.Context, c net.Conn) error {
	tc, ok := l.track(c)
	if !ok {
		return fmt.Errorf("Raft RPC layer closed")
	}

	select {
	case l.connCh <- tc:
		return nil
	case <-l.closeCh:
		_ = tc.Close()
		return fmt.Errorf("Raft RPC layer closed")
	case <-ctx.Done():
		_ = tc.Close()
		return nil
	}
}

// Accept is used to return connection which are
// dialed to be used with the Raft layer
func (l *RaftLayer) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connCh:
		return conn, nil
	case <-l.closeCh:
		return nil, fmt.Errorf("Raft RPC layer closed")
	}
}

// Close is used to stop listening for Raft connections
func (l *RaftLayer) Close() error {
	l.closeLock.Lock()
	defer l.closeLock.Unlock()

	if !l.closed {
		l.closed = true
		close(l.closeCh)
	}

	l.connsLock.Lock()
	open := make([]*trackedConn, 0, len(l.conns))
	for c := range l.conns {
		open = append(open, c)
	}
	l.connsLock.Unlock()
	for _, c := range open {
		_ = c.Close()
	}
	return nil
}

// getTLSWrapper is used to retrieve the current TLS wrapper
func (l *RaftLayer) getTLSWrapper() tlsutil.Wrapper {
	l.tlsWrapLock.RLock()
	defer l.tlsWrapLock.RUnlock()
	return l.tlsWrap
}

// ReloadTLS swaps the TLS wrapper. This is useful when upgrading or
// downgrading TLS connections.
func (l *RaftLayer) ReloadTLS(tlsWrap tlsutil.Wrapper) {
	l.tlsWrapLock.Lock()
	defer l.tlsWrapLock.Unlock()
	l.tlsWrap = tlsWrap
}

// Addr is used to return the address of the listener
func (l *RaftLayer) Addr() net.Addr {
	return l.addr
}

// Dial is used to create a new outgoing connection
func (l *RaftLayer) Dial(address raft.ServerAddress, timeout time.Duration) (net.Conn, error) {
	raw, err := net.DialTimeout("tcp", string(address), timeout)
	if err != nil {
		return nil, err
	}

	// Track the connection before the handshake so that closing the layer
	// also interrupts a handshake with a peer that accepted the connection
	// but never answers.
	conn, ok := l.track(raw)
	if !ok {
		return nil, fmt.Errorf("Raft RPC layer closed")
	}

	// The handshake is the only part of connection setup that Raft's own
	// per-RPC deadline does not cover.
	if timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	tlsWrapper := l.getTLSWrapper()

	// Check for tls mode
	if tlsWrapper != nil {
		// Switch the connection into TLS mode
		if _, err := conn.Write([]byte{byte(pool.RpcTLS)}); err != nil {
			_ = conn.Close()
			return nil, err
		}

		// Wrap the connection in a TLS client
		wrapped, err := tlsWrapper(conn)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		conn = wrapped
	}

	// Write the Raft byte to set the mode
	if _, err = conn.Write([]byte{byte(pool.RpcRaft)}); err != nil {
		_ = conn.Close()
		return nil, err
	}

	// Raft sets its own deadline for each RPC.
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}
