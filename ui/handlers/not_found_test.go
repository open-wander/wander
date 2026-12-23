package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/api"
)

const notFoundTestUUID = "11111111-2222-3333-4444-555555555555"

// newNotFoundBackend fakes the cluster API. Lookups for the "real" resources
// succeed; anything else is a 404, except an allocation ID that is not a UUID,
// which the real API rejects with a 500 naming the malformed ID.
func newNotFoundBackend(t *testing.T) *httptest.Server {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/acl/token/self":
			writeJSON(t, w, map[string]any{"AccessorID": "acc", "SecretID": "mgmt", "Name": "m", "Type": "management"})
		case r.URL.Path == "/v1/agent/members":
			writeJSON(t, w, map[string]any{"ServerName": "s1", "ServerRegion": "global", "Members": []map[string]any{
				{"Name": "real.global", "Addr": "10.0.0.1", "Port": 4648, "Status": "alive", "Tags": map[string]string{"region": "global"}},
			}})
		case r.URL.Path == "/v1/status/leader":
			writeJSON(t, w, "10.0.0.1:4647")
		case strings.HasPrefix(r.URL.Path, "/v1/allocation/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/allocation/")
			if len(id) != 36 {
				// The wording is deliberately not the server's: the UI must
				// not depend on it.
				http.Error(w, "bad allocation reference", http.StatusInternalServerError)
				return
			}
			http.Error(w, "alloc not found", http.StatusNotFound)
		case r.URL.Path == "/v1/job/web":
			writeJSON(t, w, map[string]any{"ID": "web", "Name": "web", "Namespace": "default", "TaskGroups": []map[string]any{
				{"Name": "web", "Count": 1, "Tasks": []map[string]any{{"Name": "app", "Driver": "docker"}}},
			}})
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	t.Cleanup(backend.Close)
	return backend
}

func TestMissingResourcesRenderStyledNotFound(t *testing.T) {
	getTokenCache().Clear()
	t.Cleanup(getTokenCache().Clear)
	backend := newNotFoundBackend(t)
	router := NewRouter(newJobsTestHandler(t, backend.URL))

	paths := []string{
		"/ui/foo",
		"/ui/servers/nosuch.global",
		"/ui/variables/nosuch",
		"/ui/allocations/nosuch",
		"/ui/allocations/abc",
		"/ui/allocations/" + notFoundTestUUID,
		"/ui/jobs/web/taskgroups/nosuch",
		"/ui/jobs/missing/taskgroups/web",
		"/ui/services/nosuch/extra/path",
		"/ui/evaluations/a/b/c",
		"/ui/deployments/a/b/c",
		"/ui/host-volumes/a/b/c",
		"/ui/topology/nosuch",
		"/ui/settings/nosuch",
		"/ui/csi/nosuch",
		"/ui/csi/volumes/a/b",
		"/ui/access-control/nosuch",
		"/ui/access-control/tokens/a/b",
		"/ui/access-control/policies/nosuch",
	}
	for _, path := range paths {
		for _, htmx := range []bool{false, true} {
			name := path
			if htmx {
				name += " htmx"
			}
			t.Run(name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Header.Set("X-Nomad-Token", "mgmt")
				if htmx {
					req.Header.Set(HXRequest, "true")
					req.Header.Set(HXTarget, mainContentTarget)
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				body := rec.Body.String()
				if rec.Code != http.StatusNotFound {
					t.Fatalf("status = %d, want 404; body: %s", rec.Code, body)
				}
				if strings.Contains(body, "404 page not found") {
					t.Fatalf("plain Go 404 body: %q", body)
				}
				if !strings.Contains(body, "Not Found") {
					t.Errorf("body lacks the styled not-found marker: %s", body)
				}
				if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
					t.Errorf("content type = %q", rec.Header().Get("Content-Type"))
				}
				if htmx {
					if rec.Header().Get(NavigationErrorHeader) != "true" {
						t.Errorf("missing %s header", NavigationErrorHeader)
					}
					if rec.Header().Get("HX-Push-Url") == "" {
						t.Errorf("missing HX-Push-Url header")
					}
				}
			})
		}
	}
}

func TestUpstreamFailureIsNotReportedAsNotFound(t *testing.T) {
	getTokenCache().Clear()
	t.Cleanup(getTokenCache().Clear)
	management := map[string]any{"AccessorID": "acc", "SecretID": "mgmt", "Name": "m", "Type": "management"}
	client := map[string]any{"AccessorID": "acc", "SecretID": "mgmt", "Name": "c", "Type": "client", "Policies": []string{"dev"}}
	failingBackend := func(self map[string]any) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if self != nil && r.URL.Path == "/v1/acl/token/self" {
				writeJSON(t, w, self)
				return
			}
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	refused := httptest.NewServer(http.NotFoundHandler())
	refusedURL := refused.URL
	refused.Close()

	paths := []string{
		"/ui/servers/real.global",
		"/ui/variables/some/var",
		"/ui/allocations/" + notFoundTestUUID,
		"/ui/jobs/web/taskgroups/web",
	}
	for _, tc := range []struct {
		name    string
		address string
		cached  *ACLTokenInfo
	}{
		{name: "upstream 500", address: failingBackend(management)},
		{name: "upstream 500 on the token check", address: failingBackend(nil)},
		{name: "upstream 500 on the policy read", address: failingBackend(client)},
		{name: "connection refused", address: refusedURL},
		{
			name:    "connection refused with a cached token",
			address: refusedURL,
			cached:  &ACLTokenInfo{Token: &api.ACLToken{Type: "management"}, IsValid: true, ACLEnabled: true},
		},
	} {
		router := NewRouter(newJobsTestHandler(t, tc.address))
		for _, path := range paths {
			for _, htmx := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s %s htmx=%t", tc.name, path, htmx), func(t *testing.T) {
					getTokenCache().Clear()
					if tc.cached != nil {
						getTokenCache().Set("mgmt", tc.cached, time.Minute)
					}
					req := httptest.NewRequest(http.MethodGet, path, nil)
					req.Header.Set("X-Nomad-Token", "mgmt")
					if htmx {
						req.Header.Set("HX-Request", "true")
					}
					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, req)
					body := rec.Body.String()
					if rec.Code != http.StatusServiceUnavailable {
						t.Fatalf("status = %d, want 503; body: %s", rec.Code, body)
					}
					if !strings.Contains(strings.ToLower(body), "cluster unavailable") {
						t.Errorf("not the cluster-unavailable page: %s", body)
					}
				})
			}
		}
	}
}

func TestRefusedTokenIsReportedAsForbidden(t *testing.T) {
	t.Cleanup(getTokenCache().Clear)
	for _, message := range []string{"ACL token not found", "Permission denied"} {
		t.Run(message, func(t *testing.T) {
			getTokenCache().Clear()
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, message, http.StatusForbidden)
			}))
			t.Cleanup(backend.Close)

			req := httptest.NewRequest(http.MethodGet, "/ui/variables/some/var", nil)
			req.Header.Set("X-Nomad-Token", "refused")
			rec := httptest.NewRecorder()
			NewRouter(newJobsTestHandler(t, backend.URL)).ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestStaticAndRootRoutesStayUnchanged(t *testing.T) {
	router := NewRouter(newJobsTestHandler(t, newNotFoundBackend(t).URL))

	req := httptest.NewRequest(http.MethodGet, "/ui/", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/ui/jobs" {
		t.Errorf("/ui/ = %d %q, want redirect to /ui/jobs", rec.Code, rec.Header().Get("Location"))
	}

	req = httptest.NewRequest(http.MethodGet, "/ui/static/missing.css", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "404 page not found") {
		t.Errorf("static miss = %d %q, want plain 404", rec.Code, rec.Body.String())
	}
}
