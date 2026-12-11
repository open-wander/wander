// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package agent

import "net/http"

// flushWriter flushes the response after every write, so each entry of a
// stream reaches the client as soon as it is written rather than when the
// server's buffer fills.
type flushWriter struct {
	resp http.ResponseWriter
}

func (w flushWriter) Write(p []byte) (int, error) {
	n, err := w.resp.Write(p)
	if f, ok := w.resp.(http.Flusher); ok {
		f.Flush()
	}
	return n, err
}
