// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"crypto/tls"
	"net"
	"testing"
	"time"

	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func handshakeWrapper(conn net.Conn) (net.Conn, error) {
	c := tls.Client(conn, &tls.Config{InsecureSkipVerify: true}) // #nosec G402 -- test against a peer that never answers
	if err := c.Handshake(); err != nil {
		return nil, err
	}
	return c, nil
}

// A peer that accepts the connection but never answers the TLS handshake must
// not hold a Raft replication goroutine for ever.
func TestRaftLayer_Dial_HandshakeTimeout(t *testing.T) {
	ci.Parallel(t)

	peer := newStalledPeer(t)
	defer peer.close()

	layer := NewRaftLayer(peer.ln.Addr(), handshakeWrapper)

	errCh := make(chan error, 1)
	go func() {
		_, err := layer.Dial(raft.ServerAddress(peer.ln.Addr().String()), 200*time.Millisecond)
		errCh <- err
	}()

	select {
	case err := <-errCh:
		must.Error(t, err)
	case <-time.After(10 * time.Second):
		t.Logf("goroutine dump:\n%s", goroutineDump())
		peer.close()
		<-errCh
		t.Fatal("dial did not give up on a peer that never completes the handshake")
	}
}

// Closing the layer interrupts a handshake that is in progress and closes
// established connections, whichever direction they were opened in.
func TestRaftLayer_Close_ClosesConnections(t *testing.T) {
	ci.Parallel(t)

	peer := newStalledPeer(t)
	defer peer.close()

	t.Run("dial in progress", func(t *testing.T) {
		layer := NewRaftLayer(peer.ln.Addr(), handshakeWrapper)
		errCh := make(chan error, 1)
		go func() {
			_, err := layer.Dial(raft.ServerAddress(peer.ln.Addr().String()), time.Minute)
			errCh <- err
		}()
		<-peer.accepted
		must.NoError(t, layer.Close())

		select {
		case err := <-errCh:
			must.Error(t, err)
		case <-time.After(10 * time.Second):
			peer.close()
			t.Fatal("closing the layer did not interrupt the handshake")
		}
	})

	t.Run("established and handed off", func(t *testing.T) {
		layer := NewRaftLayer(peer.ln.Addr(), nil)
		out, err := layer.Dial(raft.ServerAddress(peer.ln.Addr().String()), time.Second)
		must.NoError(t, err)

		a, b := net.Pipe()
		defer b.Close()
		go func() { _, _ = layer.Accept() }()
		must.NoError(t, layer.Handoff(t.Context(), a))

		must.NoError(t, layer.Close())

		_ = out.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err = out.Read(make([]byte, 1))
		must.ErrorContains(t, err, "closed")

		_ = b.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err = b.Read(make([]byte, 1))
		must.Error(t, err)

		// A connection arriving after close is refused and closed.
		c, d := net.Pipe()
		defer d.Close()
		must.Error(t, layer.Handoff(t.Context(), c))
	})
}
