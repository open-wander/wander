// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"net/url"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/open-wander/wander/api/internal/testutil"
	"github.com/shoenig/test/must"
)

// hostVolumeCalls runs every method that sends a request, once, with the
// given read and write options.
func hostVolumeCalls(hv *HostVolumes, q *QueryOptions, w *WriteOptions) map[string]func() error {
	vol := &HostVolume{Name: "data"}
	return map[string]func() error{
		"List": func() error { _, _, err := hv.List(nil, q); return err },
		"Info": func() error { _, _, err := hv.Info("vol-1", q); return err },
		"Create": func() error {
			_, _, err := hv.Create(&HostVolumeCreateRequest{Volume: vol}, w)
			return err
		},
		"Register": func() error {
			_, _, err := hv.Register(&HostVolumeRegisterRequest{Volume: vol}, w)
			return err
		},
		"Delete":      func() error { _, err := hv.Delete("vol-1", false, w); return err },
		"Deregister":  func() error { _, err := hv.Deregister("vol-1", false, w); return err },
		"ListClaims":  func() error { _, _, err := hv.ListClaims(nil, q); return err },
		"DeleteClaim": func() error { _, err := hv.DeleteClaim("claim-1", w); return err },
		"ListOrphans": func() error { _, _, err := hv.ListOrphans("", q); return err },
		"RemoveOrphan": func() error {
			return mustDiscard(hv.RemoveOrphan("node-a", "vol-9", HostVolumeOrphanModeForget, w))
		},
	}
}

func mustDiscard(_ *WriteMeta, err error) error { return err }

// TestHostVolumes_RegionAndNamespaceSelection checks that the region and the
// namespace of the options, or of the client configuration when the options
// leave them empty, reach every method as query parameters.
func TestHostVolumes_RegionAndNamespaceSelection(t *testing.T) {
	testutil.Parallel(t)

	tests := []struct {
		name       string
		confRegion string
		confNS     string
		region, ns string
		want       url.Values
	}{
		{"options only", "", "", "r-opt", "ns-opt", url.Values{"region": {"r-opt"}, "namespace": {"ns-opt"}}},
		{"configuration only", "r-conf", "ns-conf", "", "", url.Values{"region": {"r-conf"}, "namespace": {"ns-conf"}}},
		{"options win over configuration", "r-conf", "ns-conf", "r-opt", "ns-opt", url.Values{"region": {"r-opt"}, "namespace": {"ns-opt"}}},
		{"neither", "", "", "", "", url.Values{}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hv, recorded := newHostVolumeServer(t, "[]")
			hv.client.config.Region = tc.confRegion
			hv.client.config.Namespace = tc.confNS
			q := &QueryOptions{Region: tc.region, Namespace: tc.ns}
			w := &WriteOptions{Region: tc.region, Namespace: tc.ns}

			calls := hostVolumeCalls(hv, q, w)
			for name, call := range calls {
				before := len(recorded())
				// The reply is not valid for every method, so only the request
				// is checked here.
				_ = call()
				reqs := recorded()
				must.Len(t, before+1, reqs, must.Sprint(name))
				got := reqs[before].query
				must.Eq(t, tc.want.Get("region"), got.Get("region"), must.Sprint(name))
				must.Eq(t, tc.want.Get("namespace"), got.Get("namespace"), must.Sprint(name))
			}
		})
	}
}

// TestHostVolumes_BlockingQueryOptions checks that the wait index and the wait
// time of the query options are sent on every read method, so that a caller
// can block on a change. The client itself never loops.
func TestHostVolumes_BlockingQueryOptions(t *testing.T) {
	testutil.Parallel(t)

	hv, recorded := newHostVolumeServer(t, "[]")
	q := &QueryOptions{WaitIndex: 40, WaitTime: 5 * time.Second, AllowStale: true}
	reads := map[string]func() error{
		"List":        func() error { _, _, err := hv.List(nil, q); return err },
		"Info":        func() error { _, _, err := hv.Info("vol-1", q); return err },
		"ListClaims":  func() error { _, _, err := hv.ListClaims(nil, q); return err },
		"ListOrphans": func() error { _, _, err := hv.ListOrphans("", q); return err },
	}
	for name, call := range reads {
		before := len(recorded())
		_ = call()
		reqs := recorded()
		must.Len(t, before+1, reqs, must.Sprint(name))
		got := reqs[before].query
		must.Eq(t, "40", got.Get("index"), must.Sprint(name))
		must.Eq(t, "5000ms", got.Get("wait"), must.Sprint(name))
		must.True(t, got.Has("stale"), must.Sprint(name))
	}

	// Without the options nothing is sent, so the server answers at once.
	before := len(recorded())
	_, _, err := hv.List(nil, nil)
	must.NoError(t, err)
	got := recorded()[before].query
	must.False(t, got.Has("index"))
	must.False(t, got.Has("wait"))
	must.False(t, got.Has("stale"))
}

// TestHostVolumes_ConcurrentCalls checks that one handle serves many callers at
// once: each list call returns its own result, and every method called by every
// caller through one handle with shared options sends exactly one request. It
// asserts results and request counts only; it does not detect a data race
// without the race detector, and it does not claim to.
func TestHostVolumes_ConcurrentCalls(t *testing.T) {
	testutil.Parallel(t)

	hv, recorded := newHostVolumeServer(t, `[{"ID":"vol-1","Name":"data"}]`)

	const callers = 16
	var wg sync.WaitGroup
	errs := make([]error, callers)
	counts := make([]int, callers)
	for i := range callers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			stubs, _, err := hv.List(&HostVolumeListRequest{NodeID: "node-a"}, &QueryOptions{Namespace: "ns-a"})
			errs[i], counts[i] = err, len(stubs)
		}(i)
	}
	wg.Wait()

	for i := range callers {
		must.NoError(t, errs[i])
		must.Eq(t, 1, counts[i])
	}
	reqs := recorded()
	must.Len(t, callers, reqs)
	for _, r := range reqs {
		must.Eq(t, url.Values{"type": {"host"}, "node_id": {"node-a"}, "namespace": {"ns-a"}}, r.query)
	}

	// Every method through the same handle, with one options value shared by
	// all callers. The reply is not valid for every method, so only the
	// requests are counted.
	hv2, recorded2 := newHostVolumeServer(t, "[]")
	q := &QueryOptions{Namespace: "ns-a"}
	w := &WriteOptions{Namespace: "ns-a"}
	calls := hostVolumeCalls(hv2, q, w)
	var wg2 sync.WaitGroup
	for range callers {
		for _, call := range calls {
			wg2.Add(1)
			go func(call func() error) {
				defer wg2.Done()
				_ = call()
			}(call)
		}
	}
	wg2.Wait()
	perRoute := map[string]int{}
	for _, r := range recorded2() {
		perRoute[r.method+" "+r.path]++
	}
	must.MapLen(t, len(calls), perRoute)
	for route, n := range perRoute {
		must.Eq(t, callers, n, must.Sprint(route))
	}
}

// TestHostVolumes_MethodSet pins the exported methods of the handle. There is
// no update method, because an update is a create or a register of a volume
// with an ID, and no method reads one claim, because the server has no such
// endpoint.
func TestHostVolumes_MethodSet(t *testing.T) {
	testutil.Parallel(t)

	typ := reflect.TypeOf(&HostVolumes{})
	var got []string
	for i := range typ.NumMethod() {
		got = append(got, typ.Method(i).Name)
	}
	slices.Sort(got)
	must.Eq(t, []string{
		"Create", "Delete", "DeleteClaim", "Deregister", "Info", "List",
		"ListClaims", "ListOrphans", "Register", "RemoveOrphan",
	}, got)
}

// TestHostVolumes_TypeConstants pins the wire values of the enumerations the
// package exports for host volumes.
func TestHostVolumes_TypeConstants(t *testing.T) {
	testutil.Parallel(t)

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"state unknown", string(HostVolumeStateUnknown), ""},
		{"state requested", string(HostVolumeStateRequested), "requested"},
		{"state pending", string(HostVolumeStatePending), "pending"},
		{"state ready", string(HostVolumeStateReady), "ready"},
		{"state unavailable", string(HostVolumeStateUnavailable), "unavailable"},
		{"state deleting", string(HostVolumeStateDeleting), "deleting"},
		{"state failed", string(HostVolumeStateFailed), "failed"},
		{"origin registered", string(HostVolumeOriginRegistered), "registered"},
		{"origin plugin-created", string(HostVolumeOriginPluginCreated), "plugin-created"},
		{"attachment file-system", string(HostVolumeAttachmentModeFilesystem), "file-system"},
		{"access reader", string(HostVolumeAccessModeSingleNodeReader), "single-node-reader-only"},
		{"access writer", string(HostVolumeAccessModeSingleNodeWriter), "single-node-writer"},
		{"access single writer", string(HostVolumeAccessModeSingleNodeSingleWriter), "single-node-single-writer"},
		{"access multi writer", string(HostVolumeAccessModeSingleNodeMultiWriter), "single-node-multi-writer"},
		{"orphan delete", string(HostVolumeOrphanModeDelete), "delete"},
		{"orphan forget", string(HostVolumeOrphanModeForget), "forget"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, tc.got)
		})
	}
}
