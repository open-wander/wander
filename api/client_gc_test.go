// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shoenig/test/must"
)

// Agents refuse cross-site browser requests on the GC routes, so the client
// uses a method that says it changes state. Older agents accept any method.
func TestClientGC_UsesPUT(t *testing.T) {
	cases := []struct {
		name string
		call func(*Client) error
		path string
	}{
		{"nodes gc", func(c *Client) error { return c.Nodes().GC("node1", nil) }, "/v1/client/gc?node_id=node1"},
		{"nodes gc alloc", func(c *Client) error { return c.Nodes().GcAlloc("alloc1", nil) }, "/v1/client/allocation/alloc1/gc"},
		{"allocations gc", func(c *Client) error { return c.Allocations().GC(&Allocation{ID: "alloc1"}, nil) }, "/v1/client/allocation/alloc1/gc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var method, path string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, path = r.Method, r.URL.RequestURI()

				// An agent answers success with no body, and its compression
				// handler still sends a gzip stream when the client asks.
				must.StrContains(t, r.Header.Get("Accept-Encoding"), "gzip")
				w.Header().Set("Content-Encoding", "gzip")
				_ = gzip.NewWriter(w).Close()
			}))
			defer srv.Close()

			conf := DefaultConfig()
			conf.Address = srv.URL
			c, err := NewClient(conf)
			must.NoError(t, err)

			must.NoError(t, tc.call(c))
			must.EqOp(t, http.MethodPut, method)
			must.EqOp(t, tc.path, path)
		})
	}
}
