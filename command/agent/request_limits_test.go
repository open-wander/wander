// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
)

// filler yields an endless run of one letter without holding it in memory.
type filler struct{}

func (filler) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	return len(p), nil
}

// endlessString is a JSON body whose string value runs past size bytes.
func endlessString(size int64) io.Reader {
	return io.MultiReader(strings.NewReader(`{"TaskName":"`), io.LimitReader(filler{}, size))
}

func TestDecodeBody_SizeIsLimited(t *testing.T) {
	ci.Parallel(t)

	req := httptest.NewRequest(http.MethodPut, "/v1/jobs", endlessString(maxRequestBodyBytes))
	var out map[string]any
	err := decodeBody(req, &out)
	must.ErrorContains(t, err, "limit of "+strconv.Itoa(maxRequestBodyBytes)+" bytes")
}

func TestHTTP_AllocRestart_BodySizeIsLimited(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		req := httptest.NewRequest(http.MethodPut,
			"/v1/client/allocation/00000000-0000-0000-0000-000000000000/restart",
			endlessString(maxAllocRestartBodyBytes))
		_, err := s.Server.ClientAllocRequest(httptest.NewRecorder(), req)
		must.ErrorContains(t, err, "limit of "+strconv.Itoa(maxAllocRestartBodyBytes)+" bytes")
	})
}

func TestReadExecHandshake(t *testing.T) {
	ci.Parallel(t)

	handshake := func(token int) string {
		return `{"version":1,"auth_token":"` + strings.Repeat("a", token) + `"}`
	}

	cases := []struct {
		name       string
		send       []string
		wantErr    bool
		wantFrames int
	}{
		{name: "nothing sent", wantErr: true},
		{name: "oversized handshake", send: []string{handshake(maxExecHandshakeBytes)}, wantErr: true},
		{name: "large input follows the handshake", send: []string{handshake(36), handshake(2 * maxExecHandshakeBytes)}, wantFrames: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			type result struct {
				err    error
				frames int
			}
			results := make(chan result, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					results <- result{err: err}
					return
				}
				defer conn.Close()

				var q structs.QueryOptions
				res := result{err: readExecHandshake(conn, r, &q, time.Second)}
				if res.err == nil {
					// Outlast the handshake deadline: it must not apply to
					// the session.
					time.Sleep(1500 * time.Millisecond)
					_ = conn.WriteMessage(websocket.TextMessage, []byte("ready"))
					for {
						if _, _, err := conn.ReadMessage(); err != nil {
							break
						}
						res.frames++
					}
				}
				results <- res
			}))
			defer server.Close()

			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"?ws_handshake=true", nil)
			must.NoError(t, err)
			defer conn.Close()

			if len(tc.send) > 0 {
				_ = conn.WriteMessage(websocket.TextMessage, []byte(tc.send[0]))
			}
			if !tc.wantErr {
				_, _, err := conn.ReadMessage()
				must.NoError(t, err)
				for _, message := range tc.send[1:] {
					must.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(message)))
				}
				must.NoError(t, conn.Close())
			}

			select {
			case res := <-results:
				if tc.wantErr {
					must.Error(t, res.err)
					return
				}
				must.NoError(t, res.err)
				must.EqOp(t, tc.wantFrames, res.frames)
			case <-time.After(10 * time.Second):
				t.Fatal("handshake is still being read")
			}
		})
	}
}

// Tasks are untrusted callers of the task API, so a connection that never sends
// a request must not be held for ever.
func TestHTTP_TaskAPIServerHasTimeouts(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		select {
		case <-s.Agent.taskAPIServer.srvReadyCh:
		case <-time.After(10 * time.Second):
			t.Fatal("task API server was not set up")
		}
		srv := s.Agent.taskAPIServer.srv
		must.Positive(t, srv.ReadHeaderTimeout)
		must.Positive(t, srv.IdleTimeout)
	})
}
