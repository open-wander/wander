// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// A quiet upstream gives the reader nothing to notice a cancellation by, so the
// browser going away has to end the upstream request itself.
func TestBrowserDisconnectEndsUpstreamStream(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		serve func(*Handler) http.Handler
	}{
		{name: "logs", path: "/ui/allocations/alloc-1/logs/stream?task=web&type=stdout",
			serve: func(h *Handler) http.Handler { return NewAllocationLogsHandler(h) }},
		{name: "file", path: "/ui/allocations/alloc-1/files/stream?path=/a.log",
			serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewAllocationsHandler(h).Detail) }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			released := make(chan struct{})
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/allocation/alloc-1":
					_, _ = w.Write([]byte(`{"ID":"alloc-1"}`))
				case "/v1/client/fs/stat/alloc-1":
					_, _ = w.Write([]byte(`{"Name":"a.log","ContentType":"text/plain"}`))
				case "/v1/client/fs/logs/alloc-1", "/v1/client/fs/stream/alloc-1":
					// One frame, so that the test knows the stream is being
					// read before the browser goes away.
					_, _ = w.Write([]byte(`{"Data":"aGk="}`))
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					close(released)
				default:
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()
			defer backend.CloseClientConnections()

			ctx, disconnect := context.WithCancel(context.Background())
			defer disconnect()
			done := make(chan struct{})
			handler := test.serve(newJobsTestHandler(t, backend.URL))
			browser := &signallingRecorder{ResponseRecorder: httptest.NewRecorder(), delivered: make(chan struct{})}
			go func() {
				defer close(done)
				request := httptest.NewRequest(http.MethodGet, test.path, nil).WithContext(ctx)
				handler.ServeHTTP(browser, request)
			}()

			awaitSignal(t, browser.delivered, "the upstream frame did not reach the browser")
			disconnect()
			awaitSignal(t, done, "the handler did not return")
			awaitSignal(t, released, "the upstream request was left open")
		})
	}
}

// signallingRecorder reports the first frame written to the browser.
type signallingRecorder struct {
	*httptest.ResponseRecorder
	delivered chan struct{}
	once      sync.Once
}

func (r *signallingRecorder) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte("data: {")) {
		r.once.Do(func() { close(r.delivered) })
	}
	return r.ResponseRecorder.Write(data)
}

func awaitSignal(t *testing.T, signal <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal(failure)
	}
}

func TestExecClientFrameSizeIsLimited(t *testing.T) {
	server := newExecReaderServer(t)
	connection := server.dial(t)

	oversized := ExecMessage{Type: MsgTypeInput, Data: strings.Repeat("a", maxExecClientMessageBytes)}
	// The server may close before the whole frame is written.
	_ = connection.WriteJSON(oversized)

	awaitSignal(t, server.done, "an oversized frame did not end the session")
	if got := server.received.Load(); got != 0 {
		t.Fatalf("%d bytes of an oversized frame reached stdin", got)
	}
}
