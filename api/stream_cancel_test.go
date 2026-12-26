// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"
)

// A caller that stops reading and then cancels must not leave the reader
// goroutine blocked, which would also hold its connection open for ever.
func TestStreams_CancelReleasesConnection(t *testing.T) {
	alloc := &Allocation{ID: "a", NodeID: "n"}
	cases := []struct {
		name string
		open func(*Client, <-chan struct{}) (<-chan *StreamFrame, <-chan error)
		// closes is set where cancelling also closes the frame channel.
		closes bool
	}{
		{name: "logs", closes: true, open: func(c *Client, cancel <-chan struct{}) (<-chan *StreamFrame, <-chan error) {
			return c.AllocFS().Logs(alloc, true, "web", FSLogNameStdout, OriginStart, 0, cancel, nil)
		}},
		{name: "file", open: func(c *Client, cancel <-chan struct{}) (<-chan *StreamFrame, <-chan error) {
			return c.AllocFS().Stream(alloc, "f", OriginStart, 0, cancel, nil)
		}},
		{name: "monitor", closes: true, open: func(c *Client, cancel <-chan struct{}) (<-chan *StreamFrame, <-chan error) {
			return c.Agent().Monitor(cancel, nil)
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			released := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/v1/node/") {
					http.NotFound(w, r)
					return
				}
				defer close(released)
				frame := []byte(`{"Data":"` + strings.Repeat("YWFh", 16*1024) + `"}`)
				for {
					if _, err := w.Write(frame); err != nil {
						return
					}
				}
			}))
			defer server.Close()
			defer server.CloseClientConnections()

			client, err := NewClient(&Config{Address: server.URL})
			must.NoError(t, err)

			cancel := make(chan struct{})
			frames, _ := tc.open(client, cancel)
			must.NotNil(t, frames)
			// Wait until the buffer is full, so that the reader has to block.
			must.Wait(t, wait.InitialSuccess(
				wait.BoolFunc(func() bool { return len(frames) == cap(frames) }),
				wait.Timeout(5*time.Second),
				wait.Gap(10*time.Millisecond),
			))
			close(cancel)

			select {
			case <-released:
			case <-time.After(5 * time.Second):
				t.Fatal("the connection is still open after cancelling")
			}
			if !tc.closes {
				return
			}
			timeout := time.After(5 * time.Second)
			for {
				select {
				case _, open := <-frames:
					if !open {
						return
					}
				case <-timeout:
					t.Fatal("the frame channel was not closed")
				}
			}
		})
	}
}

// Each file read builds its own client for the node, so closing the body has to
// close that client's connection rather than leave it idle against the node's
// per-address limit. A refused read returns no body, so it closes at once.
func TestAllocFS_NodeConnectionClosed(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{name: "with the body", status: http.StatusOK},
		{name: "on a refused read", status: http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			open := map[net.Conn]bool{}
			served := 0
			node := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, "content")
			}))
			node.Config.ConnState = func(c net.Conn, state http.ConnState) {
				mu.Lock()
				defer mu.Unlock()
				switch state {
				case http.StateNew:
					open[c] = true
					served++
				case http.StateClosed:
					delete(open, c)
				}
			}
			node.Start()
			defer node.Close()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, `{"ID":"n","Status":"ready","HTTPAddr":"`+node.Listener.Addr().String()+`"}`)
			}))
			defer server.Close()

			client, err := NewClient(&Config{Address: server.URL})
			must.NoError(t, err)

			for range 3 {
				body, err := client.AllocFS().Cat(&Allocation{ID: "a", NodeID: "n"}, "f", nil)
				if tc.status != http.StatusOK {
					must.Error(t, err)
					continue
				}
				must.NoError(t, err)
				content, err := io.ReadAll(body)
				must.NoError(t, err)
				must.Eq(t, "content", string(content))
				must.NoError(t, body.Close())
			}

			must.Wait(t, wait.InitialSuccess(
				wait.BoolFunc(func() bool {
					mu.Lock()
					defer mu.Unlock()
					return served == 3 && len(open) == 0
				}),
				wait.Timeout(5*time.Second),
				wait.Gap(10*time.Millisecond),
			))
		})
	}
}

// idleCounter is a transport that counts requests to close idle connections.
type idleCounter struct {
	http.RoundTripper
	closed int
}

func (c *idleCounter) CloseIdleConnections() { c.closed++ }

// A node client that shares the caller's connection pool must not empty it.
func TestClient_CloseNodeClientLeavesSharedPool(t *testing.T) {
	transport := &idleCounter{}
	shared := &http.Client{Transport: transport}
	client := &Client{httpClient: shared}

	client.closeNodeClient(&Client{httpClient: shared})
	must.EqOp(t, 0, transport.closed)

	client.closeNodeClient(&Client{httpClient: &http.Client{Transport: transport}})
	must.EqOp(t, 1, transport.closed)
}
