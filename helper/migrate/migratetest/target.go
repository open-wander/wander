// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migratetest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Request is one request the fake target received.
type Request struct {
	Method string
	Path   string
	Query  string
	Body   string
}

// Plugin is the health of a CSI plugin on the fake target.
type Plugin struct {
	ControllerRequired bool
	ControllersHealthy int
	NodesHealthy       int
}

// Target is a fake Wander cluster for push tests. It keeps the objects that
// are written to it and answers reads from them, with the status codes and
// messages of Wander's HTTP API. Objects are keyed by kind and name, for
// example "namespace/team" or "variable/default/app/db".
type Target struct {
	*httptest.Server

	mu       sync.Mutex
	requests []Request
	objects  map[string]json.RawMessage

	// ACLDisabled makes every ACL endpoint answer as a cluster without ACLs.
	ACLDisabled bool

	// Plugins are the CSI plugins running on the target, by ID.
	Plugins map[string]Plugin

	// Nodes are the IDs of the target's nodes.
	Nodes []string

	// JobWarnings is returned with every job registration.
	JobWarnings string

	// createOnMiss holds objects that appear right after a read finds them
	// missing, to stand in for another writer racing push.
	createOnMiss map[string]string
}

// CreateOnMiss makes the object appear as soon as a read has found it
// missing.
func (tg *Target) CreateOnMiss(key, body string) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	if tg.createOnMiss == nil {
		tg.createOnMiss = map[string]string{}
	}
	tg.createOnMiss[key] = body
}

// NewTarget starts an empty fake target with the built-in namespace.
func NewTarget(t testing.TB) *Target {
	t.Helper()
	tg := &Target{
		objects: map[string]json.RawMessage{"namespace/default": json.RawMessage(`{"Name":"default"}`)},
		Plugins: map[string]Plugin{},
	}
	tg.Server = httptest.NewServer(http.HandlerFunc(tg.serve))
	t.Cleanup(tg.Close)
	return tg
}

// Put stores an object as if it already existed on the target.
func (tg *Target) Put(key, body string) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.objects[key] = json.RawMessage(body)
}

// Object returns a stored object.
func (tg *Target) Object(key string) (json.RawMessage, bool) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	o, ok := tg.objects[key]
	return o, ok
}

// SetPlugin sets the health of a CSI plugin.
func (tg *Target) SetPlugin(id string, p Plugin) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.Plugins[id] = p
}

// Requests returns every request received.
func (tg *Target) Requests() []Request {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return append([]Request(nil), tg.requests...)
}

// Writes returns the requests that were not GET requests.
func (tg *Target) Writes() []Request {
	var out []Request
	for _, r := range tg.Requests() {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

func (tg *Target) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.requests = append(tg.requests, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})

	ns := r.URL.Query().Get("namespace")
	if ns == "" {
		ns = "default"
	}
	path := r.URL.Path
	get := r.Method == http.MethodGet

	if strings.HasPrefix(path, "/v1/acl/") && tg.ACLDisabled {
		http.Error(w, "ACL support disabled", http.StatusBadRequest)
		return
	}

	switch {
	case path == "/v1/acl/policies" && get:
		tg.reply(w, []any{})
	case strings.HasPrefix(path, "/v1/acl/policy/"):
		tg.object(w, get, "acl policy/"+strings.TrimPrefix(path, "/v1/acl/policy/"), body)
	case strings.HasPrefix(path, "/v1/acl/role/name/") && get:
		tg.read(w, "acl role/"+strings.TrimPrefix(path, "/v1/acl/role/name/"))
	case path == "/v1/acl/role" && !get:
		var role struct{ ID, Name string }
		_ = json.Unmarshal(body, &role)
		if role.ID != "" {
			http.Error(w, "ID must not be set on create", http.StatusBadRequest)
			return
		}
		tg.objects["acl role/"+role.Name] = body
		tg.reply(w, json.RawMessage(body))

	case strings.HasPrefix(path, "/v1/node/pool/") && get:
		tg.read(w, "node pool/"+strings.TrimPrefix(path, "/v1/node/pool/"))
	case path == "/v1/node/pools" && !get:
		tg.storeNamed(w, "node pool/", body)

	case strings.HasPrefix(path, "/v1/namespace/") && get:
		tg.read(w, "namespace/"+strings.TrimPrefix(path, "/v1/namespace/"))
	case path == "/v1/namespace" && !get:
		tg.storeNamed(w, "namespace/", body)

	case strings.HasPrefix(path, "/v1/var/"):
		key := "variable/" + ns + "/" + strings.TrimPrefix(path, "/v1/var/")
		existing, ok := tg.objects[key]
		switch {
		case get:
			tg.read(w, key)
		case r.URL.Query().Get("cas") == "0" && ok:
			// Wander answers a check-and-set conflict with the stored
			// variable, values included.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write(existing)
		default:
			tg.objects[key] = body
			tg.reply(w, json.RawMessage(body))
		}

	case path == "/v1/volumes" && r.URL.Query().Get("type") == "host" && get:
		var stubs []json.RawMessage
		for k, v := range tg.objects {
			if strings.HasPrefix(k, "host volume/"+ns+"/") {
				stubs = append(stubs, v)
			}
		}
		tg.reply(w, stubs)
	case path == "/v1/volume/host/register" && !get:
		var req struct {
			Volume struct{ Name, NodeID, ID string }
		}
		_ = json.Unmarshal(body, &req)
		vol, _ := json.Marshal(req.Volume)
		tg.objects["host volume/"+ns+"/"+req.Volume.Name+"@"+req.Volume.NodeID] = vol
		tg.reply(w, map[string]any{"Volume": req.Volume})
	case strings.HasPrefix(path, "/v1/node/") && get:
		id := strings.TrimPrefix(path, "/v1/node/")
		for _, n := range tg.Nodes {
			if n == id {
				tg.reply(w, map[string]string{"ID": id})
				return
			}
		}
		http.Error(w, "node not found", http.StatusNotFound)

	case strings.HasPrefix(path, "/v1/volume/csi/"):
		key := "csi volume/" + ns + "/" + strings.TrimPrefix(path, "/v1/volume/csi/")
		if get {
			tg.read(w, key)
			return
		}
		var req struct{ Volumes []json.RawMessage }
		_ = json.Unmarshal(body, &req)
		if len(req.Volumes) != 1 {
			http.Error(w, "one volume expected", http.StatusBadRequest)
			return
		}
		tg.objects[key] = req.Volumes[0]
		tg.reply(w, nil)
	case strings.HasPrefix(path, "/v1/plugin/csi/") && get:
		p, ok := tg.Plugins[strings.TrimPrefix(path, "/v1/plugin/csi/")]
		if !ok {
			http.Error(w, "plugin not found", http.StatusNotFound)
			return
		}
		tg.reply(w, p)

	case strings.HasPrefix(path, "/v1/job/") && get:
		tg.read(w, "job/"+ns+"/"+strings.TrimPrefix(path, "/v1/job/"))
	case path == "/v1/jobs" && !get:
		var req struct {
			Job struct{ ID string }
		}
		_ = json.Unmarshal(body, &req)
		if req.Job.ID == "" {
			http.Error(w, "missing job ID", http.StatusBadRequest)
			return
		}
		// The whole request is kept, so that a test sees the submission.
		tg.objects["job/"+ns+"/"+req.Job.ID] = body
		tg.reply(w, map[string]string{"EvalID": "eval-1", "Warnings": tg.JobWarnings})

	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func (tg *Target) object(w http.ResponseWriter, get bool, key string, body []byte) {
	if get {
		tg.read(w, key)
		return
	}
	tg.objects[key] = body
	tg.reply(w, nil)
}

func (tg *Target) storeNamed(w http.ResponseWriter, prefix string, body []byte) {
	var named struct{ Name string }
	_ = json.Unmarshal(body, &named)
	tg.objects[prefix+named.Name] = body
	tg.reply(w, nil)
}

func (tg *Target) read(w http.ResponseWriter, key string) {
	o, ok := tg.objects[key]
	if !ok {
		if body, race := tg.createOnMiss[key]; race {
			tg.objects[key] = json.RawMessage(body)
			delete(tg.createOnMiss, key)
		}
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	tg.reply(w, o)
}

func (tg *Target) reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
