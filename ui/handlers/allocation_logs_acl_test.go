// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// logsACLBackend serves an ACL-enabled cluster where each token secret maps
// to one policy listing exactly the given capabilities. With aclDisabled set
// it answers the token lookup as a cluster without ACLs does.
func logsACLBackend(t *testing.T, grants map[string][]string, aclDisabled bool) *httptest.Server {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/acl/token/self":
			if aclDisabled {
				http.Error(w, "ACL support disabled", http.StatusBadRequest)
				return
			}
			secret := r.Header.Get("X-Nomad-Token")
			if _, ok := grants[secret]; !ok {
				http.Error(w, "ACL token not found", http.StatusForbidden)
				return
			}
			fmt.Fprintf(w, `{"AccessorID":"acc-%[1]s","SecretID":%[1]q,"Name":"t","Type":"client","Policies":["p-%[1]s"]}`, secret)
		case strings.HasPrefix(r.URL.Path, "/v1/acl/policy/p-"):
			secret := strings.TrimPrefix(r.URL.Path, "/v1/acl/policy/p-")
			quoted := make([]string, 0, len(grants[secret]))
			for _, c := range grants[secret] {
				quoted = append(quoted, fmt.Sprintf("%q", c))
			}
			rules := fmt.Sprintf(`namespace "default" { capabilities = [%s] }`, strings.Join(quoted, ","))
			_ = json.NewEncoder(w).Encode(map[string]string{"Name": "p-" + secret, "Rules": rules})
		case r.URL.Path == "/v1/allocation/alloc-1":
			_, _ = w.Write([]byte(`{"ID":"alloc-1","Namespace":"default","JobID":"job-1","TaskGroup":"g","ClientStatus":"running","DesiredStatus":"run","NodeID":"n1","TaskStates":{"web":{"State":"running"}}}`))
		case strings.HasPrefix(r.URL.Path, "/v1/client/fs/logs/"):
			// An empty body ends the stream so the positive control returns.
			w.Header().Set("Content-Type", "application/octet-stream")
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(backend.Close)
	return backend
}

func TestAllocationLogsRefuseMissingReadLogs(t *testing.T) {
	const (
		denied  = "logs-denied"
		allowed = "logs-allowed"
	)
	grants := map[string][]string{
		denied:  {"read-job"},
		allowed: {"read-job", "read-logs"},
	}
	backend := logsACLBackend(t, grants, false)
	getTokenCache().Clear()
	t.Cleanup(getTokenCache().Clear)

	markers := []string{"data-log-viewer", "data-log-connection-state"}
	get := func(t *testing.T, path, secret string, htmx bool, timeout time.Duration) *httptest.ResponseRecorder {
		t.Helper()
		router := NewRouter(newJobsTestHandler(t, backend.URL))
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if timeout > 0 {
			ctx, cancel := context.WithTimeout(req.Context(), timeout)
			t.Cleanup(cancel)
			req = req.WithContext(ctx)
		}
		req.Header.Set("X-Nomad-Token", secret)
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	pages := []struct{ name, path string }{
		{"tab", "/ui/allocations/alloc-1/logs?namespace=default"},
		{"per-task path", "/ui/allocations/alloc-1/web/logs?namespace=default"},
	}
	for _, p := range pages {
		for _, htmx := range []bool{true, false} {
			name := fmt.Sprintf("%s htmx=%t", p.name, htmx)
			t.Run(name+" refused without read-logs", func(t *testing.T) {
				rec := get(t, p.path, denied, htmx, 0)
				body := rec.Body.String()
				if rec.Code != http.StatusForbidden {
					t.Fatalf("status = %d, want 403; body: %s", rec.Code, body)
				}
				if !strings.Contains(body, "read-logs") {
					t.Errorf("body does not name read-logs")
				}
				if strings.Contains(body, "read-job") {
					t.Errorf("403 came from the read-job check, not the logs gate")
				}
				for _, m := range markers {
					if strings.Contains(body, m) {
						t.Errorf("forbidden body contains log viewer marker %q", m)
					}
				}
			})
			t.Run(name+" allowed with read-logs", func(t *testing.T) {
				rec := get(t, p.path, allowed, htmx, 0)
				body := rec.Body.String()
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200; body: %s", rec.Code, body)
				}
				if !strings.Contains(body, "data-log-viewer") {
					t.Errorf("body missing the log viewer")
				}
			})
		}
	}

	const stream = "/ui/allocations/alloc-1/logs/stream?namespace=default&task=web&type=stdout&follow=false"
	t.Run("stream refused without read-logs", func(t *testing.T) {
		rec := get(t, stream, denied, false, 2*time.Second)
		body := rec.Body.String()
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body: %s", rec.Code, body)
		}
		if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "text/event-stream") {
			t.Errorf("Content-Type = %q, want no event stream", ct)
		}
		if !strings.Contains(body, "read-logs") || strings.Contains(body, "read-job") {
			t.Errorf("body should name read-logs only: %s", body)
		}
		for _, m := range markers {
			if strings.Contains(body, m) {
				t.Errorf("forbidden stream body contains log viewer marker %q", m)
			}
		}
	})
	t.Run("stream not refused with read-logs", func(t *testing.T) {
		rec := get(t, stream, allowed, false, 2*time.Second)
		if rec.Code == http.StatusForbidden {
			t.Fatalf("stream refused despite read-logs: %s", rec.Body.String())
		}
	})
}

func TestAllocationLogsTabUnchangedWithACLsDisabled(t *testing.T) {
	backend := logsACLBackend(t, nil, true)
	getTokenCache().Clear()
	t.Cleanup(getTokenCache().Clear)

	router := NewRouter(newJobsTestHandler(t, backend.URL))
	req := httptest.NewRequest(http.MethodGet, "/ui/allocations/alloc-1/logs?namespace=default", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-log-viewer") {
		t.Fatalf("status = %d, want 200 with the log viewer; body: %s", rec.Code, rec.Body.String())
	}
}
