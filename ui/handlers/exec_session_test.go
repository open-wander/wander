// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/go-hclog"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"

	"github.com/open-wander/wander/api"
)

type execReaderServer struct {
	url      string
	done     chan struct{}
	received atomic.Int64
}

// newExecReaderServer runs only the reader of the browser's frames.
func newExecReaderServer(t *testing.T) *execReaderServer {
	t.Helper()
	result := &execReaderServer{done: make(chan struct{})}
	handler := NewExecHandler(NewHandler(hclog.NewNullLogger()))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := handler.upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer connection.Close()
		defer close(result.done)
		reader, writer := io.Pipe()
		defer writer.Close()
		go func() {
			n, _ := io.Copy(io.Discard, reader)
			result.received.Add(n)
		}()
		handler.readFromClientWebSocket(connection, writer, make(chan api.TerminalSize, 1), func() {})
	}))
	t.Cleanup(server.Close)
	result.url = "ws" + strings.TrimPrefix(server.URL, "http")
	return result
}

func (s *execReaderServer) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	connection, _, err := websocket.DefaultDialer.Dial(s.url, nil)
	must.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

// newExecSessionServer serves a whole UI exec session against an agent whose
// exec endpoint is played by agentSide.
func newExecSessionServer(t *testing.T, agentSide func(*websocket.Conn)) (string, <-chan struct{}) {
	t.Helper()
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/allocation/alloc-1":
			_, _ = w.Write([]byte(`{"ID":"alloc-1","Namespace":"default"}`))
		case "/v1/client/allocation/alloc-1/exec":
			connection, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer connection.Close()
			agentSide(connection)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(agent.Close)

	done := make(chan struct{})
	handler := NewExecHandler(newJobsTestHandler(t, agent.URL))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/ui/allocations/alloc-1/exec/ws?task=web&tty=false", done
}

// Both output streams share one connection, which allows one writer at a time.
func TestExecOutputStreamsShareTheConnection(t *testing.T) {
	const frames = 200
	url, done := newExecSessionServer(t, func(connection *websocket.Conn) {
		for range frames {
			if connection.WriteMessage(websocket.TextMessage, []byte(`{"stdout":{"data":"b3V0"}}`)) != nil ||
				connection.WriteMessage(websocket.TextMessage, []byte(`{"stderr":{"data":"ZXJy"}}`)) != nil {
				return
			}
		}
		_ = connection.WriteMessage(websocket.TextMessage, []byte(`{"exited":true,"result":{"exit_code":0}}`))
		_, _, _ = connection.ReadMessage()
	})
	browser, _, err := websocket.DefaultDialer.Dial(url, nil)
	must.NoError(t, err)
	defer browser.Close()

	output := 0
	for {
		var message ExecMessage
		must.NoError(t, browser.ReadJSON(&message))
		if message.Type == MsgTypeExit {
			break
		}
		output++
	}
	must.Eq(t, 2*frames, output)
	awaitSignal(t, done, "the session did not end")
}

// Input still pending when the command exits has no reader left, and must not
// keep the reader of the browser's frames waiting for one.
func TestExecSessionEndReleasesPendingInput(t *testing.T) {
	exit := make(chan struct{})
	url, done := newExecSessionServer(t, func(connection *websocket.Conn) {
		// Read one frame of input, then report that the command has exited.
		_, _, _ = connection.ReadMessage()
		_ = connection.WriteMessage(websocket.TextMessage, []byte(`{"exited":true,"result":{"exit_code":0}}`))
		<-exit
	})
	defer close(exit)

	before := countGoroutinesIn("readFromClientWebSocket")
	browser, _, err := websocket.DefaultDialer.Dial(url, nil)
	must.NoError(t, err)
	defer browser.Close()

	must.NoError(t, browser.WriteJSON(ExecMessage{Type: MsgTypeInput, Data: strings.Repeat("a", 8<<20)}))
	awaitSignal(t, done, "the session did not end")
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool { return countGoroutinesIn("readFromClientWebSocket") <= before }),
		wait.Timeout(5*time.Second),
		wait.Gap(20*time.Millisecond),
	))
}

func countGoroutinesIn(function string) int {
	stacks := make([]byte, 1<<22)
	stacks = stacks[:runtime.Stack(stacks, true)]
	count := 0
	for stack := range strings.SplitSeq(string(stacks), "\n\n") {
		if strings.Contains(stack, function) {
			count++
		}
	}
	return count
}
