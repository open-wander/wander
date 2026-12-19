// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/shoenig/test/must"
)

// TestExport_ResponseCap serves a namespace list over the cap, plainly and as
// a small gzip body that expands past it, and a list under the cap.
func TestExport_ResponseCap(t *testing.T) {
	t.Cleanup(func() { maxResponse = MaxResponseSize })
	maxResponse = 4096

	list := func(n int) []byte {
		return []byte(`[{"Name":"` + strings.Repeat("a", n) + `"}]`)
	}
	gzipped := func(b []byte) []byte {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(b)
		_ = zw.Close()
		return buf.Bytes()
	}

	cases := []struct {
		name string
		body []byte
		gzip bool
		err  string
	}{
		{name: "under the cap", body: list(100)},
		{name: "plain body over the cap", body: list(5000), err: "response to /v1/namespaces is larger than"},
		{name: "gzip body expanding past the cap", body: gzipped(list(1 << 20)), gzip: true,
			err: "response to /v1/namespaces is larger than"},
		{name: "gzip body under the cap", body: gzipped(list(100)), gzip: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.gzip {
				must.Less(t, 4096, len(tc.body))
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path != "/v1/namespaces" {
					_, _ = w.Write([]byte(`[]`))
					return
				}
				if tc.gzip {
					w.Header().Set("Content-Encoding", "gzip")
				}
				_, _ = w.Write(tc.body)
			}))
			t.Cleanup(srv.Close)

			e, err := (&Exporter{Config: &api.Config{Address: srv.URL}}).Export(context.Background())
			if tc.err != "" {
				must.ErrorContains(t, err, tc.err)
				_, ok := err.(*ResponseTooLargeError)
				must.True(t, ok, must.Sprintf("error type %T", err))
				return
			}
			must.NoError(t, err)
			must.Len(t, 1, e.Namespaces)
		})
	}
}
