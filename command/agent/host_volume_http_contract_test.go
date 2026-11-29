// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// The tests in this file go through the real mux, so that the status code, the
// body and the headers are the ones a caller sees. The handler tests in the
// other files call the handlers directly and cannot show those.

// hvcToken stores a policy for one namespace and returns a token for it. The
// index must be unused by the test.
func hvcToken(t *testing.T, s *TestAgent, index uint64, name, ns string, caps ...string) *structs.ACLToken {
	t.Helper()
	return mock.CreatePolicyAndToken(t, s.Agent.Server().State(), index, name, mock.NamespacePolicy(ns, "", caps))
}

// hvcRows decodes a JSON array of objects.
func hvcRows(t *testing.T, resp *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
	var rows []map[string]any
	must.NoError(t, json.Unmarshal(resp.Body.Bytes(), &rows), must.Sprint(resp.Body.String()))
	return rows
}

func hvcRowIDs(rows []map[string]any) []string {
	ids := []string{}
	for _, r := range rows {
		ids = append(ids, r["Namespace"].(string)+"/"+r["ID"].(string))
	}
	return ids
}

// hvcUpdateBody is the body of an update of a stored volume through create or
// register. Only the parameters change.
func hvcUpdateBody(id, name, plugin, params string) string {
	pluginField := ""
	if plugin != "" {
		pluginField = fmt.Sprintf(`"PluginID":%q,`, plugin)
	}
	return fmt.Sprintf(`{"Volume":{"ID":%q,"Name":%q,%s%s,"Parameters":{"k":%q}}}`, id, name, pluginField, hostVolumeCaps, params)
}

func TestHTTPContract_HostVolumeList(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedHTTPHostVolumes(t, s)
		root := s.RootToken
		list := func(query string, tok *structs.ACLToken) *httptest.ResponseRecorder {
			return hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host&"+query, "", tok)
		}

		t.Run("reply is a bare array of stubs with query headers", func(t *testing.T) {
			resp := list("", root)
			rows := hvcRows(t, resp)
			must.Eq(t, []string{"default/vol-1", "default/vol-2"}, hvcRowIDs(rows))
			// The stub leaves out the host path and everything the read API
			// keeps to the single-volume read.
			must.Eq(t, []string{"CapacityBytes", "CreateIndex", "CreateTime", "ID", "ModifyIndex", "ModifyTime",
				"Name", "Namespace", "NodeID", "NodePool", "PluginID", "State"}, hvcSortedKeys(rows[0]))
			must.Eq(t, "ready", rows[0]["State"])
			must.Eq(t, "100", resp.Header().Get("X-Nomad-Index"))
			must.Eq(t, "true", resp.Header().Get("X-Nomad-KnownLeader"))
			must.NotEq(t, "", resp.Header().Get("X-Nomad-LastContact"))
			must.Eq(t, "", resp.Header().Get("X-Nomad-NextToken"))
		})

		t.Run("an empty result is an empty array, not null", func(t *testing.T) {
			resp := list("node_pool=nope", root)
			must.Eq(t, 200, resp.Code)
			must.Eq(t, "[]", strings.TrimSpace(resp.Body.String()))
			resp = list("namespace=nope", root)
			must.Eq(t, "[]", strings.TrimSpace(resp.Body.String()))
		})

		t.Run("node filters", func(t *testing.T) {
			for _, tc := range []struct {
				query string
				want  []string
			}{
				{"namespace=*&node_id=node-1", []string{"default/vol-1", "ns-b/vol-3"}},
				{"namespace=*&node_id=node-2", []string{"default/vol-2"}},
				{"namespace=*&node_pool=default&node_id=node-2", []string{"default/vol-2"}},
				{"namespace=*&node_pool=default&node_id=node-9", []string{}},
			} {
				must.Eq(t, tc.want, hvcRowIDs(hvcRows(t, list(tc.query, root))), must.Sprint(tc.query))
			}
		})

		t.Run("refused queries use the wrapper status and a fixed or parser text", func(t *testing.T) {
			mustFixedError(t, list("prefix=%00", root), 400, "invalid namespace or prefix")
			mustFixedError(t, list("index=x", root), 400, "Invalid index")
			mustFixedError(t, list("wait=x", root), 400, "Invalid wait time")
			resp := list("filter="+url.QueryEscape("(("), root)
			must.Eq(t, 400, resp.Code)
			must.StrContains(t, resp.Body.String(), "failed to create result paginator")
			must.Eq(t, 405, hostVolumeServe(t, s, http.MethodDelete, "/v1/volumes?type=host", "", root).Code)
		})

		t.Run("a read changes nothing", func(t *testing.T) {
			n, idx := hostVolumeCount(t, s)
			for range 3 {
				hvcRows(t, list("namespace=*", root))
			}
			n2, idx2 := hostVolumeCount(t, s)
			must.Eq(t, n, n2)
			must.Eq(t, idx, idx2)
		})

		t.Run("the token decides what is listed", func(t *testing.T) {
			readerB := hvcToken(t, s, 300, "list-b", "ns-b", acl.NamespaceCapabilityHostVolumeRead)
			must.Eq(t, []string{"ns-b/vol-3"}, hvcRowIDs(hvcRows(t, list("namespace=*", readerB))))
			mustFixedError(t, list("", readerB), 403, "Permission denied")
			mustFixedError(t, list("", nil), 403, "Permission denied")
			// The read capability is enough; no other capability is needed.
			must.Eq(t, []string{"ns-b/vol-3"}, hvcRowIDs(hvcRows(t, list("namespace=ns-b", readerB))))
		})
	})
}

func hvcSortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestHTTPContract_HostVolumeGet(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedHTTPHostVolumes(t, s)
		root := s.RootToken
		get := func(path string, tok *structs.ACLToken) *httptest.ResponseRecorder {
			return hostVolumeServe(t, s, http.MethodGet, path, "", tok)
		}

		t.Run("reply is the volume with its host path and query headers", func(t *testing.T) {
			resp := get("/v1/volume/host/vol-1", root)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			var vol map[string]any
			must.NoError(t, json.Unmarshal(resp.Body.Bytes(), &vol))
			must.Eq(t, "vol-1", vol["ID"])
			must.Eq(t, "/synthetic/vol-1", vol["HostPath"])
			must.Eq(t, "ready", vol["State"])
			must.Eq(t, "default", vol["Namespace"])
			must.Eq(t, "100", resp.Header().Get("X-Nomad-Index"))
			must.Eq(t, "true", resp.Header().Get("X-Nomad-KnownLeader"))
			must.NotEq(t, "", resp.Header().Get("X-Nomad-LastContact"))
		})

		t.Run("errors", func(t *testing.T) {
			// A missing volume still carries the table index, so a caller can
			// block on its creation.
			resp := get("/v1/volume/host/nope", root)
			mustFixedError(t, resp, 404, "volume not found")
			must.Eq(t, "100", resp.Header().Get("X-Nomad-Index"))
			mustFixedError(t, get("/v1/volume/host/vol-3", root), 404, "volume not found")
			mustFixedError(t, get("/v1/volume/host/vol-1?namespace=*", root), 400, "a volume read needs a single namespace")
			mustFixedError(t, get("/v1/volume/host/", root), 404, "resource not found")
			mustFixedError(t, get("/v1/volume/host/vol-1/extra", root), 404, "resource not found")
			mustFixedError(t, get("/v1/volume/host/vol-1?index=x", root), 400, "Invalid index")
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
				mustFixedError(t, hostVolumeServe(t, s, method, "/v1/volume/host/vol-1", "", root), 405, "Invalid method")
			}
		})

		t.Run("force is not read", func(t *testing.T) {
			must.Eq(t, 200, get("/v1/volume/host/vol-1?force=yes", root).Code)
		})

		t.Run("namespace selects the volume", func(t *testing.T) {
			resp := get("/v1/volume/host/vol-3?namespace=ns-b", root)
			must.Eq(t, 200, resp.Code)
			must.StrContains(t, resp.Body.String(), `"Namespace":"ns-b"`)
		})

		t.Run("a read changes nothing", func(t *testing.T) {
			before := volumeStored(t, s, "vol-1")
			n, idx := hostVolumeCount(t, s)
			get("/v1/volume/host/vol-1", root)
			get("/v1/volume/host/nope", root)
			n2, idx2 := hostVolumeCount(t, s)
			must.Eq(t, n, n2)
			must.Eq(t, idx, idx2)
			must.True(t, before.Equal(volumeStored(t, s, "vol-1")))
		})

		t.Run("auth", func(t *testing.T) {
			readerB := hvcToken(t, s, 300, "get-b", "ns-b", acl.NamespaceCapabilityHostVolumeRead)
			mustFixedError(t, get("/v1/volume/host/vol-1", nil), 403, "Permission denied")
			mustFixedError(t, get("/v1/volume/host/vol-1", readerB), 403, "Permission denied")
			must.Eq(t, 200, get("/v1/volume/host/vol-3?namespace=ns-b", readerB).Code)
			// The capability is checked before the volume is looked up, so a
			// caller without it cannot tell a missing volume from a stored one.
			mustFixedError(t, get("/v1/volume/host/nope", readerB), 403, "Permission denied")
		})
	})
}

// A claim has no read of its own: the claim list narrowed by claim_id is the
// only way to read one.
func TestHTTPContract_HostVolumeClaimRead(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedHTTPClaims(t, s, standardClaims...)
		root := s.RootToken

		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodHead} {
			resp := hostVolumeServe(t, s, method, "/v1/volumes/claim/c-aaa", "", root)
			must.Eq(t, 405, resp.Code, must.Sprint(method))
			if method != http.MethodHead {
				must.Eq(t, "Invalid method", resp.Body.String(), must.Sprint(method))
			}
		}
		mustFixedError(t, hostVolumeServe(t, s, http.MethodGet, "/v1/volumes/claim/", "", root), 404, "resource not found")
		mustFixedError(t, hostVolumeServe(t, s, http.MethodGet, "/v1/volumes/claim/c-aaa/x", "", root), 404, "resource not found")
		// The sample path in the public documentation is not routed for any method.
		must.Eq(t, 404, hostVolumeServe(t, s, http.MethodGet, "/v1/volume/claim/c-aaa", "", root).Code)

		// The list narrowed by claim_id reads one claim.
		resp := hostVolumeServe(t, s, http.MethodGet, "/v1/volumes/claims?claim_id=c-aaa", "", root)
		rows := hvcRows(t, resp)
		must.Len(t, 1, rows)
		must.Eq(t, "c-aaa", rows[0]["ID"])
		must.Eq(t, "vol-data-a", rows[0]["VolumeID"])

		// A refused read changes no claim.
		store := s.Agent.Server().State()
		for _, id := range []string{"c-aaa", "c-aab", "c-bbb"} {
			c, err := store.DynamicHostVolumeClaimByID(nil, "default", id)
			must.NoError(t, err)
			must.NotNil(t, c, must.Sprint(id))
		}
	})
}

func TestHTTPContract_HostVolumePagination(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedHTTPHostVolumes(t, s)
		root := s.RootToken
		beforeN, beforeIdx := hostVolumeCount(t, s)
		list := func(query string) *httptest.ResponseRecorder {
			return hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host&namespace=*&"+query, "", root)
		}

		t.Run("pages follow the namespace and ID order and end with no token", func(t *testing.T) {
			var got []string
			token := ""
			for page := range 3 {
				q := "per_page=1"
				if token != "" {
					q += "&next_token=" + url.QueryEscape(token)
				}
				resp := list(q)
				ids := hvcRowIDs(hvcRows(t, resp))
				must.Len(t, 1, ids, must.Sprintf("page %d", page))
				got = append(got, ids...)
				token = resp.Header().Get("X-Nomad-NextToken")
				if page < 2 {
					must.NotEq(t, "", token, must.Sprintf("page %d", page))
				}
			}
			must.Eq(t, "", token)
			must.Eq(t, []string{"default/vol-1", "default/vol-2", "ns-b/vol-3"}, got)
		})

		t.Run("a page larger than the result has no token", func(t *testing.T) {
			resp := list("per_page=10")
			must.Len(t, 3, hvcRows(t, resp))
			must.Eq(t, "", resp.Header().Get("X-Nomad-NextToken"))
		})

		t.Run("the token keeps the filter of its page", func(t *testing.T) {
			resp := list("per_page=1&node_id=node-1")
			must.Eq(t, []string{"default/vol-1"}, hvcRowIDs(hvcRows(t, resp)))
			next := list("per_page=1&node_id=node-1&next_token=" + url.QueryEscape(resp.Header().Get("X-Nomad-NextToken")))
			must.Eq(t, []string{"ns-b/vol-3"}, hvcRowIDs(hvcRows(t, next)))
		})

		t.Run("unreadable paging input", func(t *testing.T) {
			// A per_page that is not a number is ignored, so every volume is
			// returned; a token that names no stored volume gives an empty page.
			must.Len(t, 3, hvcRows(t, list("per_page=x")))
			resp := list("next_token=zzz")
			must.Eq(t, 200, resp.Code)
			must.Eq(t, "[]", strings.TrimSpace(resp.Body.String()))
		})

		t.Run("a filter expression applies before the page is cut", func(t *testing.T) {
			resp := list("per_page=1&filter=" + url.QueryEscape(`NodeID == "node-2"`))
			must.Eq(t, []string{"default/vol-2"}, hvcRowIDs(hvcRows(t, resp)))
			must.Eq(t, "", resp.Header().Get("X-Nomad-NextToken"))
		})

		t.Run("a token pages only what it may read", func(t *testing.T) {
			readerB := hvcToken(t, s, 300, "page-b", "ns-b", acl.NamespaceCapabilityHostVolumeRead)
			resp := hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host&namespace=*&per_page=1", "", readerB)
			must.Eq(t, []string{"ns-b/vol-3"}, hvcRowIDs(hvcRows(t, resp)))
			must.Eq(t, "", resp.Header().Get("X-Nomad-NextToken"))
		})

		t.Run("paging changes nothing", func(t *testing.T) {
			n, idx := hostVolumeCount(t, s)
			must.Eq(t, beforeN, n)
			must.Eq(t, beforeIdx, idx)
		})
	})
}

// A page is found from the key in its token, so a volume written between two
// pages is neither skipped nor repeated.
func TestHTTPContract_HostVolumePageStability(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		seedWritableHostVolumes(t, s)
		list := func(query string) *httptest.ResponseRecorder {
			return hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host&per_page=1&"+query, "", nil)
		}
		first := list("")
		must.Eq(t, []string{"default/pc-1"}, hvcRowIDs(hvcRows(t, first)))
		token := first.Header().Get("X-Nomad-NextToken")
		must.NotEq(t, "", token)

		// The new volume has a generated ID, which sorts before the first page.
		made := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hostVolumeNoNodeBody, nil)
		must.Eq(t, 200, made.Code, must.Sprint(made.Body.String()))

		var got []string
		for range 5 {
			if token == "" {
				break
			}
			resp := list("next_token=" + url.QueryEscape(token))
			got = append(got, hvcRowIDs(hvcRows(t, resp))...)
			token = resp.Header().Get("X-Nomad-NextToken")
		}
		must.Eq(t, []string{"default/pc-failed", "default/reg-1"}, got)
	})
}

func TestHTTPContract_HostVolumePrefix(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		root := s.RootToken
		seedHTTPHostVolumes(t, s)
		list := func(query string) *httptest.ResponseRecorder {
			return hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host&"+query, "", root)
		}
		for _, tc := range []struct {
			query string
			want  []string
		}{
			{"prefix=vol-1", []string{"default/vol-1"}},
			{"prefix=vol-", []string{"default/vol-1", "default/vol-2"}},
			{"namespace=*&prefix=vol-", []string{"default/vol-1", "default/vol-2", "ns-b/vol-3"}},
			{"namespace=ns-b&prefix=vol-", []string{"ns-b/vol-3"}},
			{"namespace=*&prefix=vol-3", []string{"ns-b/vol-3"}},
			{"namespace=*&prefix=vol-1", []string{"default/vol-1"}},
			{"prefix=VOL", []string{}},
			{"prefix=vol-1x", []string{}},
			{"prefix=", []string{"default/vol-1", "default/vol-2"}},
		} {
			must.Eq(t, tc.want, hvcRowIDs(hvcRows(t, list(tc.query))), must.Sprint(tc.query))
		}

		// A prefix is a list filter only: the read and the removals take the
		// full ID and give 404 for a prefix of one.
		mustFixedError(t, hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/vol-", "", root), 404, "volume not found")
		mustFixedError(t, hostVolumeServe(t, s, http.MethodDelete, "/v1/volume/host/vol-/delete", "", root), 404, "volume not found")
		mustFixedError(t, hostVolumeServe(t, s, http.MethodDelete, "/v1/volume/host/vol-/deregister", "", root), 404, "volume not found")
		mustFixedError(t, list("prefix=%00"), 400, "invalid namespace or prefix")

		// A prefix narrows what the token may read and never widens it.
		readerB := hvcToken(t, s, 300, "prefix-b", "ns-b", acl.NamespaceCapabilityHostVolumeRead)
		resp := hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host&namespace=*&prefix=vol-", "", readerB)
		must.Eq(t, []string{"ns-b/vol-3"}, hvcRowIDs(hvcRows(t, resp)))
		mustFixedError(t, hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host&prefix=vol-", "", readerB), 403, "Permission denied")

		// A list by prefix changes nothing.
		n, idx := hostVolumeCount(t, s)
		list("prefix=vol")
		n2, idx2 := hostVolumeCount(t, s)
		must.Eq(t, n, n2)
		must.Eq(t, idx, idx2)
	})
}

// hvcBlockingGet runs a blocking GET in the background and returns its result
// channel with the time the call started.
func hvcBlockingGet(t *testing.T, s *TestAgent, path string, index uint64, wait time.Duration) (<-chan *httptest.ResponseRecorder, time.Time) {
	t.Helper()
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	full := fmt.Sprintf("%s%sindex=%d&wait=%dms", path, sep, index, wait.Milliseconds())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func(p string) { done <- hostVolumeServe(t, s, http.MethodGet, p, "", nil) }(full)
	return done, time.Now()
}

func hvcIndex(t *testing.T, resp *httptest.ResponseRecorder) uint64 {
	t.Helper()
	idx, err := strconv.ParseUint(resp.Header().Get("X-Nomad-Index"), 10, 64)
	must.NoError(t, err, must.Sprint(resp.Header().Get("X-Nomad-Index")))
	return idx
}

// A blocking query on the volume list or on one volume returns when a volume
// is written and not when a claim is.
func TestHTTPContract_HostVolumeBlocking(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		seedHTTPClaims(t, s, standardClaims...)
		const wait = 1500 * time.Millisecond

		for _, tc := range []struct{ name, path, claim string }{
			{"list", "/v1/volumes?type=host&namespace=*", "c-aab"},
			{"get", "/v1/volume/host/vol-data-a", "c-bbb"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				first := hostVolumeServe(t, s, http.MethodGet, tc.path, "", nil)
				must.Eq(t, 200, first.Code, must.Sprint(first.Body.String()))
				index := hvcIndex(t, first)
				must.Eq(t, "true", first.Header().Get("X-Nomad-KnownLeader"))

				// A claim write moves the claims table only, so the query
				// runs out its wait and reports the same index.
				done, started := hvcBlockingGet(t, s, tc.path, index, wait)
				time.Sleep(200 * time.Millisecond)
				del := hostVolumeServe(t, s, http.MethodDelete, "/v1/volumes/claim/"+tc.claim, "", nil)
				must.Eq(t, 200, del.Code, must.Sprint(del.Body.String()))
				select {
				case resp := <-done:
					must.Eq(t, 200, resp.Code)
					must.Eq(t, index, hvcIndex(t, resp), must.Sprint("a claim write woke the query"))
					// The table index of a fresh read has not moved either.
					again := hostVolumeServe(t, s, http.MethodGet, tc.path, "", nil)
					must.Eq(t, index, hvcIndex(t, again), must.Sprint("a claim write moved the volume index"))
					must.Greater(t, 1200*time.Millisecond, time.Since(started), must.Sprint("returned before its wait"))
				case <-time.After(10 * time.Second):
					t.Fatal("a blocking query did not return after its wait")
				}

				// A volume write wakes it, with a higher index and the headers.
				done, _ = hvcBlockingGet(t, s, tc.path, index, 20*time.Second)
				time.Sleep(200 * time.Millisecond)
				upd := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create",
					hvcUpdateBody("vol-data-a", "data-a", "plug", tc.name), nil)
				must.Eq(t, 200, upd.Code, must.Sprint(upd.Body.String()))
				select {
				case resp := <-done:
					must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
					must.Greater(t, index, hvcIndex(t, resp))
					must.Eq(t, "true", resp.Header().Get("X-Nomad-KnownLeader"))
					must.NotEq(t, "", resp.Header().Get("X-Nomad-LastContact"))
				case <-time.After(10 * time.Second):
					t.Fatal("a blocking query did not wake on a volume write")
				}
			})
		}
	})
}

func TestHTTPContract_HostVolumeRegion(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedWritableHostVolumes(t, s)
		beforeN, beforeIdx := hostVolumeCount(t, s)
		root := s.RootToken

		// A region with no server is refused by the wrapper, with the status
		// and text of any other forwarding failure, and nothing is written.
		for _, tc := range []struct{ method, path, body string }{
			{http.MethodGet, "/v1/volumes?type=host&region=nowhere", ""},
			{http.MethodGet, "/v1/volume/host/pc-1?region=nowhere", ""},
			{http.MethodPut, "/v1/volume/host/create?region=nowhere", hostVolumeNoNodeBody},
			{http.MethodPut, "/v1/volume/host/register?region=nowhere", `{"Volume":{"Name":"data-a"}}`},
			{http.MethodDelete, "/v1/volume/host/pc-failed/delete?region=nowhere", ""},
			{http.MethodDelete, "/v1/volume/host/reg-1/deregister?region=nowhere", ""},
			{http.MethodGet, "/v1/volumes/claims?region=nowhere", ""},
			{http.MethodDelete, "/v1/volumes/claim/c1?region=nowhere", ""},
		} {
			// The region is refused before the token is checked, so a caller
			// with no token gets the same reply as one with the management token.
			for _, tok := range []*structs.ACLToken{nil, root} {
				resp := hostVolumeServe(t, s, tc.method, tc.path, tc.body, tok)
				mustFixedError(t, resp, 500, "No path to region")
			}
		}
		n, idx := hostVolumeCount(t, s)
		must.Eq(t, beforeN, n)
		must.Eq(t, beforeIdx, idx)
		must.NotNil(t, volumeStored(t, s, "pc-failed"))

		// The region of this server is accepted.
		region := s.Agent.config.Region
		must.NotEq(t, "", region)
		resp := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/pc-1?region="+url.QueryEscape(region), "", root)
		must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))

		// A region named in the body is not read: only the query names one.
		body := `{"Region":"nowhere","Volume":{"Region":"nowhere","Name":"data-a","PluginID":"mkdir","NodePool":"pool-none",` + hostVolumeCaps + `}}`
		resp = hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", body, root)
		must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
		must.StrContains(t, *decodeHostVolumeWrite(t, resp).Warnings, "ignored unknown fields: Region")
	})
}

func TestHTTPContract_HostVolumeMalformedID(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		seedHTTPHostVolumes(t, s)
		beforeN, beforeIdx := hostVolumeCount(t, s)

		long := strings.Repeat("a", 5000)
		for _, tc := range []struct {
			name, method, path string
			code               int
			text               string
		}{
			// The ID is looked up as a literal key. A NUL is refused by the
			// state store key check, not looked up.
			{"NUL byte", http.MethodGet, "/v1/volume/host/vol%00x", 400, "invalid volume ID"},
			{"NUL byte on delete", http.MethodDelete, "/v1/volume/host/vol%00x/delete", 400, "invalid volume ID"},
			{"NUL byte on deregister", http.MethodDelete, "/v1/volume/host/vol%00x/deregister", 400, "invalid volume ID"},
			// The mux hands the handler the decoded path, so an encoded slash
			// is a separator to the handler and the route is not found.
			{"encoded slash", http.MethodGet, "/v1/volume/host/a%2Fb", 404, "resource not found"},
			{"encoded slash on delete", http.MethodDelete, "/v1/volume/host/a%2Fb/delete", 404, "resource not found"},
			{"empty ID on delete", http.MethodDelete, "/v1/volume/host//delete", 307, ""},
			{"prefix of an ID", http.MethodGet, "/v1/volume/host/vol-", 404, "volume not found"},
			{"prefix on delete", http.MethodDelete, "/v1/volume/host/vol-/delete", 404, "volume not found"},
			{"trailing space", http.MethodGet, "/v1/volume/host/vol-1%20", 404, "volume not found"},
			{"upper case", http.MethodGet, "/v1/volume/host/VOL-1", 404, "volume not found"},
			{"non-ASCII", http.MethodGet, "/v1/volume/host/%C3%A9", 404, "volume not found"},
			{"over-long", http.MethodGet, "/v1/volume/host/" + long, 404, "volume not found"},
			{"over-long on delete", http.MethodDelete, "/v1/volume/host/" + long + "/delete", 404, "volume not found"},
			// The mux cleans a doubled slash and a dot segment by redirect.
			{"doubled slash", http.MethodGet, "/v1/volume/host//vol-1", 307, ""},
			{"dot segment", http.MethodGet, "/v1/volume/host/../vol-1", 307, ""},
			// Not a UUID, and accepted: the ID is a literal key, and the
			// server assigns UUIDs only to the volumes it creates.
			{"not a UUID", http.MethodGet, "/v1/volume/host/vol-1", 200, ""},
		} {
			resp := hostVolumeServe(t, s, tc.method, tc.path, "", nil)
			must.Eq(t, tc.code, resp.Code, must.Sprint(tc.name+": "+resp.Body.String()))
			if tc.text != "" {
				must.Eq(t, tc.text, resp.Body.String(), must.Sprint(tc.name))
			}
		}

		// The refusals wrote nothing and removed nothing.
		n, idx := hostVolumeCount(t, s)
		must.Eq(t, beforeN, n)
		must.Eq(t, beforeIdx, idx)
		must.NotNil(t, volumeStored(t, s, "vol-1"))
	})
}

func TestHTTPContract_HostVolumePermissionDenied(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedHTTPClaims(t, s, standardClaims...)
		beforeN, beforeIdx := hostVolumeCount(t, s)

		none := hvcToken(t, s, 300, "no-caps", "default", acl.NamespaceCapabilityListJobs)
		elsewhere := hvcToken(t, s, 310, "elsewhere", "ns-b",
			acl.NamespaceCapabilityHostVolumeWrite, acl.NamespaceCapabilityHostVolumeRead)
		sentinel := hvcToken(t, s, 320, "sentinel", "default", acl.NamespaceCapabilitySentinelOverride)
		put := `{"Volume":{"Name":"data-z","PluginID":"mkdir","NodePool":"pool-none",` + hostVolumeCaps + `}}`
		for _, tc := range []struct {
			name, method, path, body string
		}{
			{"list", http.MethodGet, "/v1/volumes?type=host", ""},
			{"get", http.MethodGet, "/v1/volume/host/vol-data-a", ""},
			{"create", http.MethodPut, "/v1/volume/host/create", put},
			{"register", http.MethodPut, "/v1/volume/host/register", `{"Volume":{"Name":"data-z"}}`},
			{"delete", http.MethodDelete, "/v1/volume/host/vol-data-a/delete", ""},
			{"deregister", http.MethodDelete, "/v1/volume/host/vol-data-a/deregister", ""},
			{"claim list", http.MethodGet, "/v1/volumes/claims", ""},
			{"claim delete", http.MethodDelete, "/v1/volumes/claim/c-aaa", ""},
		} {
			for who, tok := range map[string]*structs.ACLToken{
				"no token": nil, "other capability": none, "other namespace": elsewhere, "sentinel only": sentinel,
			} {
				resp := hostVolumeServe(t, s, tc.method, tc.path, tc.body, tok)
				mustFixedError(t, resp, 403, "Permission denied")
				must.Eq(t, "", resp.Header().Get("X-Nomad-Index"), must.Sprint(tc.name+" "+who))
			}
		}

		// A token that does not exist is refused with the same status.
		bad := &structs.ACLToken{SecretID: "00000000-0000-0000-0000-000000000000"}
		resp := hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host", "", bad)
		must.Eq(t, 403, resp.Code, must.Sprint(resp.Body.String()))

		// None of the refusals changed a volume or a claim.
		n, idx := hostVolumeCount(t, s)
		must.Eq(t, beforeN, n)
		must.Eq(t, beforeIdx, idx)
		must.NotNil(t, volumeStored(t, s, "vol-data-a"))
		c, err := s.Agent.Server().State().DynamicHostVolumeClaimByID(nil, "default", "c-aaa")
		must.NoError(t, err)
		must.NotNil(t, c)
	})
}

// A volume may be named by a caller only to read, update or remove it: the ID
// of a new volume is assigned by the server.
func TestHTTPContract_HostVolumeID(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		seedWritableHostVolumes(t, s)
		uuidPattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

		ids := map[string]bool{}
		for range 3 {
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hostVolumeNoNodeBody, nil)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			id := decodeHostVolumeWrite(t, resp).Volume["ID"].(string)
			must.True(t, uuidPattern.MatchString(id), must.Sprint(id))
			// A write reply is not a blocking query.
			must.Eq(t, "", resp.Header().Get("X-Nomad-KnownLeader"))
			must.Eq(t, "", resp.Header().Get("X-Nomad-LastContact"))
			ids[id] = true
			get := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/"+id, "", nil)
			must.Eq(t, 200, get.Code)
		}
		must.MapLen(t, 3, ids, must.Sprint("each create assigns a new ID"))

		// An ID that is not stored cannot be chosen by the caller: it is an
		// update of a volume that does not exist, and nothing is written.
		n, idx := hostVolumeCount(t, s)
		chosen := `{"Volume":{"ID":"11111111-2222-3333-4444-555555555555","Name":"data-a","PluginID":"mkdir","NodePool":"pool-none",` + hostVolumeCaps + `}}`
		for _, path := range []string{"create", "register"} {
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+path, chosen, nil)
			mustFixedError(t, resp, 404, "volume not found")
		}
		n2, idx2 := hostVolumeCount(t, s)
		must.Eq(t, n, n2)
		must.Eq(t, idx, idx2)

		// An update keeps the ID, and the ID is matched exactly.
		resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hvcUpdateBody("pc-1", "pc-name", "plug", "v"), nil)
		must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
		must.Eq(t, "pc-1", decodeHostVolumeWrite(t, resp).Volume["ID"])
		resp = hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hvcUpdateBody("PC-1", "pc-name", "plug", "v"), nil)
		mustFixedError(t, resp, 404, "volume not found")

		// The same holds for a register of a registered volume.
		resp = hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/register", hvcUpdateBody("reg-1", "reg-name", "", "v"), nil)
		must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
		must.Eq(t, "reg-1", decodeHostVolumeWrite(t, resp).Volume["ID"])
		must.NotEq(t, "", resp.Header().Get("X-Nomad-Index"))
		must.Eq(t, "", resp.Header().Get("X-Nomad-KnownLeader"))
		must.Eq(t, "", resp.Header().Get("X-Nomad-LastContact"))
	})
}

// PolicyOverride is accepted and has no effect: it needs no capability beyond
// the one of the call, and a call with it stores what a call without it stores.
func TestHTTPContract_HostVolumePolicyOverride(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedWritableHostVolumes(t, s)
		creator := hvcToken(t, s, 300, "creator", "default", acl.NamespaceCapabilityHostVolumeCreate)
		registrar := hvcToken(t, s, 310, "registrar", "default", acl.NamespaceCapabilityHostVolumeRegister)
		sentinel := hvcToken(t, s, 320, "sentinel", "default", acl.NamespaceCapabilitySentinelOverride)
		const warning = "PolicyOverride has no effect: Wander has no policy engine"

		volume := `"Volume":{"Name":"data-a","PluginID":"mkdir","NodePool":"pool-none",` + hostVolumeCaps + `}`
		without := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", `{`+volume+`}`, creator)
		must.Eq(t, 200, without.Code, must.Sprint(without.Body.String()))
		withOut := decodeHostVolumeWrite(t, without)
		must.Nil(t, withOut.Warnings)

		for _, tc := range []struct {
			name, path, body string
			tok              *structs.ACLToken
			code             int
			warning          bool
		}{
			{"create, true", "create", `{"PolicyOverride":true,` + volume + `}`, creator, 200, true},
			{"create, false", "create", `{"PolicyOverride":false,` + volume + `}`, creator, 200, false},
			{"create, absent", "create", `{` + volume + `}`, creator, 200, false},
			{"update, true", "create", `{"PolicyOverride":true,"Volume":` + hvcUpdateBody("pc-1", "pc-name", "plug", "o")[10:], creator, 200, true},
			{"register update, true", "register", `{"PolicyOverride":true,"Volume":` + hvcUpdateBody("reg-1", "reg-name", "", "o")[10:], registrar, 200, true},
			{"sentinel alone does not create", "create", `{"PolicyOverride":true,` + volume + `}`, sentinel, 403, false},
			{"wrong type", "create", `{"PolicyOverride":"yes",` + volume + `}`, creator, 400, false},
		} {
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+tc.path, tc.body, tc.tok)
			must.Eq(t, tc.code, resp.Code, must.Sprint(tc.name+": "+resp.Body.String()))
			if tc.code != 200 {
				continue
			}
			out := decodeHostVolumeWrite(t, resp)
			if tc.warning {
				must.NotNil(t, out.Warnings, must.Sprint(tc.name))
				must.Eq(t, warning, *out.Warnings, must.Sprint(tc.name))
			} else {
				must.Nil(t, out.Warnings, must.Sprint(tc.name))
			}
			if strings.HasPrefix(tc.name, "create") {
				// The stored result does not depend on the flag.
				must.Eq(t, any(withOut.Volume["State"]), any(out.Volume["State"]), must.Sprint(tc.name))
				must.Eq(t, any(withOut.Volume["StatusDescription"]), any(out.Volume["StatusDescription"]), must.Sprint(tc.name))
			}
		}
	})
}

func TestHTTPContract_HostVolumeNamespace(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		seedWritableHostVolumes(t, s)
		root := s.RootToken
		// A volume with no eligible node is stored in state failed and has no
		// node, so a delete of it needs no client.
		made := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create?namespace=ns-b", hostVolumeNoNodeBody, root)
		must.Eq(t, 200, made.Code, must.Sprint(made.Body.String()))
		bID := decodeHostVolumeWrite(t, made).Volume["ID"].(string)
		writerB := hvcToken(t, s, 300, "writer-b", "ns-b", acl.NamespaceCapabilityHostVolumeWrite)
		beforeN, beforeIdx := hostVolumeCount(t, s)

		serve := func(method, path, body string, tok *structs.ACLToken) *httptest.ResponseRecorder {
			return hostVolumeServe(t, s, method, path, body, tok)
		}

		t.Run("default namespace when none is named", func(t *testing.T) {
			must.Eq(t, 200, serve(http.MethodGet, "/v1/volume/host/pc-1", "", root).Code)
			mustFixedError(t, serve(http.MethodGet, "/v1/volume/host/"+bID, "", root), 404, "volume not found")
			must.Eq(t, 200, serve(http.MethodGet, "/v1/volume/host/"+bID+"?namespace=ns-b", "", root).Code)
		})

		t.Run("one namespace for a write or a read of one volume", func(t *testing.T) {
			for _, tc := range []struct{ method, path, body, text string }{
				{http.MethodPut, "/v1/volume/host/create?namespace=*", hostVolumeNoNodeBody, "a volume write needs a single namespace"},
				{http.MethodPut, "/v1/volume/host/register?namespace=*", `{"Volume":{"Name":"data-a"}}`, "a volume write needs a single namespace"},
				{http.MethodDelete, "/v1/volume/host/" + bID + "/delete?namespace=*", "", "a volume write needs a single namespace"},
				{http.MethodDelete, "/v1/volume/host/" + bID + "/deregister?namespace=*", "", "a volume write needs a single namespace"},
				{http.MethodGet, "/v1/volume/host/" + bID + "?namespace=*", "", "a volume read needs a single namespace"},
				{http.MethodDelete, "/v1/volumes/claim/c1?namespace=*", "", "a claim delete needs a single namespace"},
			} {
				mustFixedError(t, serve(tc.method, tc.path, tc.body, root), 400, tc.text)
			}
		})

		t.Run("a namespace that is not stored", func(t *testing.T) {
			mustFixedError(t, serve(http.MethodPut, "/v1/volume/host/create?namespace=nope", hostVolumeNoNodeBody, root), 400, "namespace not found")
			resp := serve(http.MethodGet, "/v1/volumes?type=host&namespace=nope", "", root)
			must.Eq(t, "[]", strings.TrimSpace(resp.Body.String()))
			mustFixedError(t, serve(http.MethodGet, "/v1/volume/host/pc-1?namespace=nope", "", root), 404, "volume not found")
		})

		t.Run("a token is scoped to its namespace", func(t *testing.T) {
			mustFixedError(t, serve(http.MethodDelete, "/v1/volume/host/"+bID+"/delete", "", writerB), 403, "Permission denied")
			mustFixedError(t, serve(http.MethodDelete, "/v1/volume/host/pc-failed/delete?namespace=ns-b", "", writerB), 404, "volume not found")
			resp := serve(http.MethodDelete, "/v1/volume/host/"+bID+"/delete?namespace=ns-b", "", writerB)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			must.Eq(t, "", resp.Body.String())
		})

		n, idx2 := hostVolumeCount(t, s)
		must.Eq(t, beforeN-1, n)
		must.Greater(t, beforeIdx, idx2)
		must.NotNil(t, volumeStored(t, s, "pc-failed"))
	})
}

func TestHTTPContract_HostVolumeMissingNode(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		gone := "00000000-0000-0000-0000-000000000001"
		pc, reg := structs.DynamicHostVolumeOriginPluginCreated, structs.DynamicHostVolumeOriginRegistered
		st := structs.DynamicHostVolumeStateReady
		seedRemoveVolumes(t, s, []removeFixture{
			{"pc-lost-1", gone, pc, st}, {"pc-lost-2", gone, pc, st},
			{"reg-lost-1", gone, reg, st}, {"reg-lost-2", gone, reg, st},
		})
		n, idx := hostVolumeCount(t, s)

		// A new volume on a node that is not stored is refused before any write.
		for _, tc := range []struct{ path, body string }{
			{"create", `{"Volume":{"Name":"data-a","PluginID":"mkdir","NodeID":"` + gone + `",` + hostVolumeCaps + `}}`},
			{"register", `{"Volume":{"Name":"data-a","NodeID":"` + gone + `","HostPath":"/x",` + hostVolumeCaps + `}}`},
		} {
			mustFixedError(t, hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+tc.path, tc.body, nil), 400, "node_not_found")
		}
		n2, idx2 := hostVolumeCount(t, s)
		must.Eq(t, n, n2)
		must.Eq(t, idx, idx2)

		// A stored volume whose node is gone is removed only with force, and
		// the refusal without it changes nothing.
		for _, tc := range []struct{ id, action string }{{"pc-lost-1", "delete"}, {"reg-lost-1", "deregister"}} {
			resp := hostVolumeServe(t, s, http.MethodDelete, "/v1/volume/host/"+tc.id+"/"+tc.action, "", nil)
			mustFixedError(t, resp, 400, "node is unknown, force is needed to remove the volume")
			must.NotNil(t, volumeStored(t, s, tc.id))
		}
		for _, tc := range []struct{ id, action string }{{"pc-lost-1", "delete"}, {"reg-lost-1", "deregister"}} {
			resp := hostVolumeServe(t, s, http.MethodDelete, "/v1/volume/host/"+tc.id+"/"+tc.action+"?force=true", "", nil)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			must.Nil(t, volumeStored(t, s, tc.id))
		}
		// The volume is still read while its node is gone.
		resp := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/pc-lost-2", "", nil)
		must.Eq(t, 200, resp.Code)
		must.StrContains(t, resp.Body.String(), `"NodeID":"`+gone+`"`)
	})
}

func TestHTTPContract_HostVolumeUnavailablePlugin(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		node := seedRemoveNode(t, s, structs.NodeStatusReady)
		seedWritableHostVolumes(t, s)
		n, _ := hostVolumeCount(t, s)

		// A ready node that does not run the plugin is not eligible, and the
		// reply is a stored volume in state failed, not an HTTP error.
		for i, tc := range []struct{ name, body, description string }{
			{"named node", `{"Volume":{"Name":"data-a","PluginID":"nonesuch","NodeID":"` + node + `",` + hostVolumeCaps + `}}`,
				`^no_eligible_node: plugin_unhealthy=1$`},
			{"pool without the plugin", `{"Volume":{"Name":"data-b","PluginID":"nonesuch","NodePool":"pool-none",` + hostVolumeCaps + `}}`,
				`^no_eligible_node: node_pool=\d+$`},
		} {
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", tc.body, nil)
			must.Eq(t, 200, resp.Code, must.Sprint(tc.name+": "+resp.Body.String()))
			must.NotEq(t, "", resp.Header().Get("X-Nomad-Index"))
			out := decodeHostVolumeWrite(t, resp)
			must.Eq(t, "failed", out.Volume["State"], must.Sprint(tc.name))
			must.True(t, regexp.MustCompile(tc.description).MatchString(out.Volume["StatusDescription"].(string)),
				must.Sprint(tc.name+": "+out.Volume["StatusDescription"].(string)))
			must.Nil(t, out.Warnings)

			// The failed record is stored, listed and readable, and is not
			// updated afterwards.
			id := out.Volume["ID"].(string)
			stored := volumeStored(t, s, id)
			must.NotNil(t, stored)
			must.Eq(t, structs.DynamicHostVolumeStateFailed, stored.State)
			get := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/"+id, "", nil)
			must.StrContains(t, get.Body.String(), `"State":"failed"`)
			n2, _ := hostVolumeCount(t, s)
			must.Eq(t, n+i+1, n2)
			upd := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hvcUpdateBody(id, stored.Name, "nonesuch", "x"), nil)
			mustFixedError(t, upd, 409, `volume state is "failed"`)
		}
	})
}

func TestHTTPContract_HostVolumeInvalidTransition(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		pc, reg := structs.DynamicHostVolumeOriginPluginCreated, structs.DynamicHostVolumeOriginRegistered
		states := []structs.DynamicHostVolumeState{
			structs.DynamicHostVolumeStateRequested, structs.DynamicHostVolumeStatePending, structs.DynamicHostVolumeStateReady,
			structs.DynamicHostVolumeStateUnavailable, structs.DynamicHostVolumeStateDeleting, structs.DynamicHostVolumeStateFailed,
		}
		var fixtures []removeFixture
		for _, st := range states {
			fixtures = append(fixtures,
				removeFixture{"pc-upd-" + string(st), "node-1", pc, st}, removeFixture{"reg-upd-" + string(st), "node-1", reg, st},
				removeFixture{"pc-del-" + string(st), "", pc, st}, removeFixture{"reg-del-" + string(st), "", reg, st})
		}
		fixtures = append(fixtures,
			removeFixture{"pc-del-none", "", pc, structs.DynamicHostVolumeStateUnknown},
			removeFixture{"reg-del-none", "", reg, structs.DynamicHostVolumeStateUnknown},
			removeFixture{"pc-upd-none", "node-1", pc, structs.DynamicHostVolumeStateUnknown})
		seedRemoveVolumes(t, s, fixtures)

		// An update is made only from ready. The state is in the text, and the
		// refusal changes neither the record nor the table index.
		for _, st := range states {
			for _, kind := range []struct{ prefix, path, plugin string }{{"pc", "create", "plug"}, {"reg", "register", ""}} {
				id := kind.prefix + "-upd-" + string(st)
				before := volumeStored(t, s, id)
				_, idx := hostVolumeCount(t, s)
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+kind.path,
					hvcUpdateBody(id, before.Name, kind.plugin, "x"), nil)
				if st == structs.DynamicHostVolumeStateReady {
					must.Eq(t, 200, resp.Code, must.Sprint(id+": "+resp.Body.String()))
					continue
				}
				mustFixedError(t, resp, 409, fmt.Sprintf("volume state is %q", st))
				must.True(t, before.Equal(volumeStored(t, s, id)), must.Sprint(id))
				_, idx2 := hostVolumeCount(t, s)
				must.Eq(t, idx, idx2, must.Sprint(id))
			}
		}
		// The state is read from the stored record: a State in the body is
		// not applied.
		forced := strings.Replace(hvcUpdateBody("pc-upd-ready", "name-pc-upd-ready", "plug", "y"), `"Parameters"`, `"State":"failed","Parameters"`, 1)
		resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", forced, nil)
		must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
		must.Eq(t, structs.DynamicHostVolumeStateReady, volumeStored(t, s, "pc-upd-ready").State)

		resp = hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hvcUpdateBody("pc-upd-none", "name-pc-upd-none", "plug", "x"), nil)
		mustFixedError(t, resp, 409, `volume state is "none"`)

		// A removal marks the volume deleting from every state but one with
		// no state, and a repeat of a removal already under way is accepted.
		for _, st := range states {
			for _, kind := range []struct{ prefix, action string }{{"pc", "delete"}, {"reg", "deregister"}} {
				id := kind.prefix + "-del-" + string(st)
				resp := hostVolumeServe(t, s, http.MethodDelete, "/v1/volume/host/"+id+"/"+kind.action, "", nil)
				must.Eq(t, 200, resp.Code, must.Sprint(id+": "+resp.Body.String()))
				must.Nil(t, volumeStored(t, s, id), must.Sprint(id))
			}
		}
		for _, id := range []string{"pc-del-none", "reg-del-none"} {
			action := "delete"
			if strings.HasPrefix(id, "reg") {
				action = "deregister"
			}
			before := volumeStored(t, s, id)
			resp := hostVolumeServe(t, s, http.MethodDelete, "/v1/volume/host/"+id+"/"+action, "", nil)
			mustFixedError(t, resp, 409, "volume changed concurrently, retry")
			must.True(t, before.Equal(volumeStored(t, s, id)), must.Sprint(id))
		}
	})
}

func TestHTTPContract_HostVolumeLifecycleReads(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		pc := structs.DynamicHostVolumeOriginPluginCreated
		states := []structs.DynamicHostVolumeState{
			structs.DynamicHostVolumeStateRequested, structs.DynamicHostVolumeStatePending, structs.DynamicHostVolumeStateReady,
			structs.DynamicHostVolumeStateUnavailable, structs.DynamicHostVolumeStateDeleting, structs.DynamicHostVolumeStateFailed,
		}
		var fixtures []removeFixture
		for _, st := range states {
			fixtures = append(fixtures, removeFixture{"vol-" + string(st), "", pc, st})
		}
		seedRemoveVolumes(t, s, fixtures)
		stored := map[string]*structs.DynamicHostVolume{}
		for _, st := range states {
			stored["vol-"+string(st)] = volumeStored(t, s, "vol-"+string(st))
		}
		n, idx := hostVolumeCount(t, s)

		// Every state is listed and read with its State, and the reads change
		// neither a record nor the table index.
		listed := map[string]any{}
		for _, row := range hvcRows(t, hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host", "", nil)) {
			listed[row["ID"].(string)] = row["State"]
		}
		must.MapLen(t, len(states), listed)
		for _, st := range states {
			id := "vol-" + string(st)
			must.Eq(t, any(string(st)), listed[id], must.Sprint(id))
			resp := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/"+id, "", nil)
			must.Eq(t, 200, resp.Code)
			must.StrContains(t, resp.Body.String(), fmt.Sprintf(`"State":%q`, st), must.Sprint(id))
			must.True(t, stored[id].Equal(volumeStored(t, s, id)), must.Sprint(id))
		}
		n2, idx2 := hostVolumeCount(t, s)
		must.Eq(t, n, n2)
		must.Eq(t, idx, idx2)
	})
}

// Updates of one ready volume made together are each applied or refused with a
// fixed text, and the stored volume is the last one applied.
func TestHTTPContract_HostVolumeUpdateRace(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		seedWritableHostVolumes(t, s)

		const callers = 12
		type result struct {
			code  int
			body  string
			index string
			param string
		}
		results := make([]result, callers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range callers {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				param := fmt.Sprintf("value-%02d", i)
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create",
					hvcUpdateBody("pc-1", "pc-name", "plug", param), nil)
				results[i] = result{resp.Code, resp.Body.String(), resp.Header().Get("X-Nomad-Index"), param}
			}(i)
		}
		close(start)
		wg.Wait()

		applied := 0
		lastIndex := uint64(0)
		for _, r := range results {
			switch r.code {
			case 200:
				applied++
				out := hostVolumeWriteReply{}
				must.NoError(t, json.Unmarshal([]byte(r.body), &out))
				must.Eq(t, "ready", out.Volume["State"])
				idx, err := strconv.ParseUint(r.index, 10, 64)
				must.NoError(t, err)
				lastIndex = max(lastIndex, idx)
			case 409:
				must.True(t, r.body == "volume changed concurrently, retry" || r.body == "operation in progress",
					must.Sprint(r.body))
			default:
				t.Fatalf("unexpected reply %d %q", r.code, r.body)
			}
		}
		must.Greater(t, 0, applied, must.Sprint("at least one update is applied"))

		// The stored volume holds the parameter of an applied update, at the
		// index of the last one.
		stored := volumeStored(t, s, "pc-1")
		must.Eq(t, structs.DynamicHostVolumeStateReady, stored.State)
		must.Eq(t, lastIndex, stored.ModifyIndex)
		matched := false
		for _, r := range results {
			if r.code == 200 && stored.Parameters["k"] == r.param {
				matched = true
			}
		}
		must.True(t, matched, must.Sprint("the stored parameters are those of an applied update: "+stored.Parameters["k"]))
	})
}

// Removals and claim deletes made together each get one outcome: one is
// applied and the others find the record gone or the removal in progress.
func TestHTTPContract_HostVolumeDeleteRace(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		seedHTTPClaims(t, s, standardClaims...)
		// A volume with no eligible node is stored failed with no node, so
		// its delete needs no client.
		made := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hostVolumeNoNodeBody, nil)
		must.Eq(t, 200, made.Code, must.Sprint(made.Body.String()))
		raceID := decodeHostVolumeWrite(t, made).Volume["ID"].(string)

		const callers = 10
		for _, tc := range []struct {
			name, path string
			gone       func() bool
			missing    string
		}{
			{"volume", "/v1/volume/host/" + raceID + "/delete", func() bool { return volumeStored(t, s, raceID) == nil }, "volume not found"},
			{"claim", "/v1/volumes/claim/c-aaa", func() bool {
				c, err := s.Agent.Server().State().DynamicHostVolumeClaimByID(nil, "default", "c-aaa")
				must.NoError(t, err)
				return c == nil
			}, "claim not found"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				codes := make([]int, callers)
				bodies := make([]string, callers)
				start := make(chan struct{})
				var wg sync.WaitGroup
				for i := range callers {
					wg.Add(1)
					go func(i int, path string) {
						defer wg.Done()
						<-start
						resp := hostVolumeServe(t, s, http.MethodDelete, path, "", nil)
						codes[i], bodies[i] = resp.Code, resp.Body.String()
					}(i, tc.path)
				}
				close(start)
				wg.Wait()

				applied := 0
				for i := range callers {
					switch codes[i] {
					case 200:
						applied++
						must.Eq(t, "", bodies[i])
					case 404:
						must.Eq(t, tc.missing, bodies[i])
					case 409:
						must.True(t, bodies[i] == "operation in progress" || bodies[i] == "volume changed concurrently, retry",
							must.Sprint(bodies[i]))
					default:
						t.Fatalf("unexpected reply %d %q", codes[i], bodies[i])
					}
				}
				must.Greater(t, 0, applied)
				must.True(t, tc.gone())
			})
		}
	})
}
