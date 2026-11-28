// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
)

// Synthetic volumes shared by the status, delete, claim and orphan tests.
const (
	hostIDPlugin     = "aaaa1111-0000-4000-8000-000000000001"
	hostIDRegistered = "aaaa2222-0000-4000-8000-000000000002"
	hostIDOther      = "cccc3333-0000-4000-8000-000000000003"
)

// hostCall is one request the fake received.
type hostCall struct {
	Method string
	Path   string
	Query  url.Values
}

// fakeHostOps stands in for the host volume list, read, delete, claim and
// orphan endpoints and records every request. A volume is only visible in its
// own namespace, or in all of them for the wildcard, as on the real server.
type fakeHostOps struct {
	*httptest.Server

	mu sync.Mutex

	vols    []*api.HostVolume
	csi     []*api.CSIVolumeListStub
	claims  []*api.HostVolumeClaim
	orphans []*api.HostVolumeOrphan

	// csiStatus, when set, is the status of every CSI list reply, and
	// hostListStatus that of every host list reply.
	csiStatus      int
	hostListStatus int
	// csiRead serves a CSI volume read for each CSI stub. It is off by
	// default so that tests can show a lookup reached the CSI read.
	csiRead bool
	// mutateStatus, when set, is the status of every removal.
	mutateStatus int
	mutateBody   string

	calls []hostCall
}

func newFakeHostOps(t *testing.T) *fakeHostOps {
	t.Helper()
	f := &fakeHostOps{}
	f.vols = []*api.HostVolume{
		{
			ID: hostIDPlugin, Name: "data-a", Namespace: "default", NodeID: "node-1111", NodePool: "pool-a",
			PluginID: "mkdir", HostPath: "/srv/synthetic-a", CapacityBytes: 1 << 30,
			State: api.HostVolumeStateReady, Origin: api.HostVolumeOriginPluginCreated,
			CreateTime: 1_700_000_000_000_000_000, ModifyTime: 1_700_000_100_000_000_000,
			Attachments: []*api.HostVolumeAttachment{{
				AllocationID: "alloc-1111-2222", NodeID: "node-1111",
				AttachmentMode: api.HostVolumeAttachmentModeFilesystem,
				AccessMode:     api.HostVolumeAccessModeSingleNodeWriter,
			}},
		},
		{
			ID: hostIDRegistered, Name: "data-b", Namespace: "default", NodeID: "node-2222", NodePool: "pool-b",
			PluginID: "mkdir", HostPath: "/srv/synthetic-b", CapacityBytes: 2 << 30,
			State: api.HostVolumeStateReady, Origin: api.HostVolumeOriginRegistered,
		},
		{
			ID: hostIDOther, Name: "data-c", Namespace: "ns-c", NodeID: "node-3333", NodePool: "pool-a",
			PluginID: "mkdir", CapacityBytes: 1 << 30,
			State: api.HostVolumeStateReady, Origin: api.HostVolumeOriginPluginCreated,
		},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeHostOps) record(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, hostCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()})
}

// mutations are the requests that are not reads.
func (f *fakeHostOps) mutations() []hostCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []hostCall
	for _, c := range f.calls {
		if c.Method != http.MethodGet {
			out = append(out, c)
		}
	}
	return out
}

// reads are the GET requests for a path.
func (f *fakeHostOps) reads(path string) []hostCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []hostCall
	for _, c := range f.calls {
		if c.Method == http.MethodGet && c.Path == path {
			out = append(out, c)
		}
	}
	return out
}

func reqNamespace(r *http.Request) string {
	if ns := r.URL.Query().Get("namespace"); ns != "" {
		return ns
	}
	return "default"
}

func inNamespace(want, have string) bool {
	return want == "*" || want == have
}

func (f *fakeHostOps) serve(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	f.mu.Lock()
	defer f.mu.Unlock()

	q := r.URL.Query()
	ns := reqNamespace(r)
	path := r.URL.Path

	reply := func(v any) {
		w.Header().Set("X-Nomad-Index", "10")
		_ = json.NewEncoder(w).Encode(v)
	}
	refuse := func() bool {
		if f.mutateStatus != 0 {
			http.Error(w, f.mutateBody, f.mutateStatus)
			return true
		}
		return false
	}

	switch {
	case path == "/v1/volumes" && r.Method == http.MethodGet:
		prefix := q.Get("prefix")
		if q.Get("type") == "csi" {
			if f.csiStatus != 0 {
				http.Error(w, "csi list refused", f.csiStatus)
				return
			}
			out := []*api.CSIVolumeListStub{}
			for _, v := range f.csi {
				if strings.HasPrefix(v.ID, prefix) && inNamespace(ns, v.Namespace) {
					out = append(out, v)
				}
			}
			reply(out)
			return
		}
		if f.hostListStatus != 0 {
			http.Error(w, "host list refused", f.hostListStatus)
			return
		}
		out := []*api.HostVolumeStub{}
		for _, v := range f.vols {
			if !strings.HasPrefix(v.ID, prefix) || !inNamespace(ns, v.Namespace) {
				continue
			}
			if n := q.Get("node_id"); n != "" && n != v.NodeID {
				continue
			}
			if p := q.Get("node_pool"); p != "" && p != v.NodePool {
				continue
			}
			out = append(out, &api.HostVolumeStub{
				ID: v.ID, Name: v.Name, Namespace: v.Namespace, PluginID: v.PluginID,
				NodeID: v.NodeID, NodePool: v.NodePool, CapacityBytes: v.CapacityBytes, State: v.State,
			})
		}
		reply(out)

	case strings.HasPrefix(path, "/v1/volume/host/orphan/") && r.Method == http.MethodDelete:
		if refuse() {
			return
		}
		reply(struct{}{})

	case strings.HasPrefix(path, "/v1/volume/host/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "/v1/volume/host/")
		for _, v := range f.vols {
			if v.ID == id && inNamespace(ns, v.Namespace) && ns != "*" {
				reply(v)
				return
			}
		}
		http.Error(w, "volume not found", http.StatusNotFound)

	case strings.HasPrefix(path, "/v1/volume/host/") && r.Method == http.MethodDelete:
		if refuse() {
			return
		}
		rest := strings.TrimPrefix(path, "/v1/volume/host/")
		id, _, _ := strings.Cut(rest, "/")
		for _, v := range f.vols {
			if v.ID == id && v.Namespace == ns {
				reply(struct{}{})
				return
			}
		}
		http.Error(w, "volume not found", http.StatusNotFound)

	case path == "/v1/volumes/claims" && r.Method == http.MethodGet:
		out := []*api.HostVolumeClaim{}
		for _, c := range f.claims {
			if !strings.HasPrefix(c.ID, q.Get("claim_id")) || !inNamespace(ns, c.Namespace) {
				continue
			}
			if j := q.Get("job_id"); j != "" && j != c.JobID {
				continue
			}
			if g := q.Get("task_group"); g != "" && g != c.TaskGroupName {
				continue
			}
			if n := q.Get("volume_name"); n != "" && n != c.VolumeName {
				continue
			}
			out = append(out, c)
		}
		reply(out)

	case strings.HasPrefix(path, "/v1/volumes/claim/") && r.Method == http.MethodDelete:
		if refuse() {
			return
		}
		id := strings.TrimPrefix(path, "/v1/volumes/claim/")
		for _, c := range f.claims {
			if c.ID == id && c.Namespace == ns {
				reply(struct{}{})
				return
			}
		}
		http.Error(w, "claim not found", http.StatusNotFound)

	case path == "/v1/volumes/host/orphans" && r.Method == http.MethodGet:
		out := []*api.HostVolumeOrphan{}
		for _, o := range f.orphans {
			if n := q.Get("node_id"); n != "" && n != o.NodeID {
				continue
			}
			if inNamespace(ns, o.Namespace) {
				out = append(out, o)
			}
		}
		reply(out)

	case f.csiRead && strings.HasPrefix(path, "/v1/volume/csi/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "/v1/volume/csi/")
		for _, v := range f.csi {
			if v.ID == id && inNamespace(ns, v.Namespace) {
				reply(&api.CSIVolume{ID: v.ID, Name: v.Name, Namespace: v.Namespace, PluginID: v.PluginID})
				return
			}
		}
		http.Error(w, "volume not found", http.StatusNotFound)

	default:
		http.Error(w, "unexpected request", http.StatusTeapot)
	}
}

// hostUI is a mock UI whose input is the given answer.
func hostUI(answer string) *cli.MockUi {
	ui := cli.NewMockUi()
	if answer != "" {
		ui.InputReader = strings.NewReader(answer + "\n")
	}
	return ui
}

func fakeTerminal(yes bool) func() bool { return func() bool { return yes } }
