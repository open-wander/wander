// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/go-msgpack/codec"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
)

// Frames already buffered keep arriving after the session's handler has failed
// and stopped listening, so the forwarder has to stop at its first failure.
func TestForwardExecInput_StopsWhenSessionIsGone(t *testing.T) {
	ci.Parallel(t)

	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		handlerSide, sessionSide := net.Pipe()
		_ = handlerSide.Close()

		// Room for what the session's two senders report, as in the handler.
		errCh := make(chan HTTPCodedError, 2)
		errCh <- nil
		forwardExecInput(codec.NewEncoder(sessionSide, structs.MsgpackHandle), conn, errCh)
		close(done)
	}))
	defer server.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	must.NoError(t, err)
	defer conn.Close()

	for range 5 {
		if conn.WriteMessage(websocket.TextMessage, []byte(`{}`)) != nil {
			break
		}
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("input forwarder is still running")
	}
}

// The limit on a frame of an established session, which is larger than the one
// on the handshake that opens it.
func TestHTTP_AllocExec_FrameSizeIsLimited(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		// The session has to stay open while the frame is sent.
		alloc := mockFSAlloc(s.client.NodeID(), map[string]any{
			"run_for":      "30s",
			"exec_command": map[string]any{"run_for": "30s"},
		})
		addAllocToClient(s, alloc, runningClientAlloc)

		url := "ws://" + s.Server.Addr + "/v1/client/allocation/" + alloc.ID +
			`/exec?task=web&command=["x"]&ws_handshake=true`
		// A buffer this large sends the message as one frame, so that it is
		// refused from its header.
		dialer := &websocket.Dialer{WriteBufferSize: maxExecWebsocketMessageBytes + 1024}
		conn, _, err := dialer.Dial(url, nil)
		must.NoError(t, err)
		defer conn.Close()

		must.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"version":1}`)))
		frame := `{"stdin":{"data":"` + strings.Repeat("A", maxExecWebsocketMessageBytes) + `"}}`
		_ = conn.WriteMessage(websocket.TextMessage, []byte(frame))

		must.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
		for err == nil {
			_, _, err = conn.ReadMessage()
		}
		must.True(t, websocket.IsCloseError(err, websocket.CloseMessageTooBig), must.Sprintf("got %v", err))
	})
}

// The connection is taken over from the HTTP server, so a refused handshake
// has to close it or it stays open for as long as the caller likes.
func TestHTTP_AllocExec_FailedHandshakeClosesConnection(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		url := "ws://" + s.Server.Addr +
			`/v1/client/allocation/00000000-0000-0000-0000-000000000000/exec?task=web&command=["x"]&ws_handshake=true`
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		must.NoError(t, err)
		defer conn.Close()

		must.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"version":2}`)))
		must.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
		_, _, err = conn.ReadMessage()
		must.True(t, websocket.IsCloseError(err, websocket.ClosePolicyViolation), must.Sprintf("got %v", err))

		// Read past the close message: only the end of the TCP stream shows
		// that the agent let go of the connection.
		raw := conn.UnderlyingConn()
		must.NoError(t, raw.SetReadDeadline(time.Now().Add(10*time.Second)))
		_, err = io.ReadAll(raw)

		// A reset is a close too; only running into the deadline means the
		// agent kept the connection.
		must.False(t, errors.Is(err, os.ErrDeadlineExceeded), must.Sprintf("got %v", err))
	})
}
