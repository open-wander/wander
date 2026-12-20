package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newAllocationTabACLBackend serves an ACL-enabled cluster where each token
// secret maps to one policy granting read-job plus the listed capabilities.
func newAllocationTabACLBackend(t *testing.T, grants map[string][]string) *httptest.Server {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/acl/token/self":
			secret := r.Header.Get("X-Nomad-Token")
			if _, ok := grants[secret]; !ok {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("ACL token not found"))
				return
			}
			fmt.Fprintf(w, `{"AccessorID":"acc-%[1]s","SecretID":%[1]q,"Name":"t","Type":"client","Policies":["p-%[1]s"]}`, secret)
		case strings.HasPrefix(r.URL.Path, "/v1/acl/policy/p-"):
			secret := strings.TrimPrefix(r.URL.Path, "/v1/acl/policy/p-")
			caps := append([]string{`"read-job"`}, quotePolicyCapabilities(grants[secret])...)
			rules := fmt.Sprintf(`namespace "default" { capabilities = [%s] }`, strings.Join(caps, ","))
			resp := map[string]string{"Name": "p-" + secret, "Rules": rules}
			_ = json.NewEncoder(w).Encode(resp)
		case r.URL.Path == "/v1/allocation/alloc-1":
			_, _ = w.Write([]byte(`{"ID":"alloc-1","Namespace":"default","JobID":"web","TaskGroup":"g","ClientStatus":"running","DesiredStatus":"run","NodeID":"n1","AllocatedResources":{"Tasks":{"main":{}}},"TaskStates":{"main":{"State":"running"},"sidecar":{"State":"running"}}}`))
		case strings.HasPrefix(r.URL.Path, "/v1/client/fs/ls/"):
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(backend.Close)
	return backend
}

func quotePolicyCapabilities(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		out = append(out, fmt.Sprintf("%q", s))
	}
	return out
}

func TestAllocationTabsRefuseMissingCapability(t *testing.T) {
	execMarkers := []string{`id="exec-command"`, `id="exec-task-select"`}
	fileMarkers := []string{`id="files-container"`, `id="file-preview-panel"`}

	tests := []struct {
		name       string
		path       string
		capability string
		markers    []string
		// subRoute paths return a fragment, so the marker check is skipped
		// for the positive control.
		positiveMarkers bool
	}{
		{name: "exec", path: "/ui/allocations/alloc-1/exec", capability: "alloc-exec", markers: execMarkers, positiveMarkers: true},
		{name: "files", path: "/ui/allocations/alloc-1/files", capability: "read-fs", markers: fileMarkers, positiveMarkers: true},
		{name: "files list sub-route", path: "/ui/allocations/alloc-1/files/list", capability: "read-fs", markers: fileMarkers},
		{name: "legacy fs route", path: "/ui/allocations/alloc-1/fs/", capability: "read-fs", markers: fileMarkers, positiveMarkers: true},
		{name: "legacy task fs route", path: "/ui/allocations/alloc-1/main/fs/", capability: "read-fs", markers: fileMarkers, positiveMarkers: true},
	}

	grants := map[string][]string{}
	for i, tt := range tests {
		grants[fmt.Sprintf("deny-%d", i)] = nil
		grants[fmt.Sprintf("allow-%d", i)] = []string{tt.capability}
	}
	backend := newAllocationTabACLBackend(t, grants)
	getTokenCache().Clear()
	t.Cleanup(getTokenCache().Clear)

	get := func(t *testing.T, path, secret string) (int, string) {
		t.Helper()
		router := NewRouter(newJobsTestHandler(t, backend.URL))
		req := httptest.NewRequest(http.MethodGet, path+"?namespace=default", nil)
		req.Header.Set("X-Nomad-Token", secret)
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	for i, tt := range tests {
		t.Run(tt.name+" refused without capability", func(t *testing.T) {
			code, body := get(t, tt.path, fmt.Sprintf("deny-%d", i))
			if code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body: %s", code, body)
			}
			if !strings.Contains(body, tt.capability) {
				t.Errorf("body does not name %q", tt.capability)
			}
			if strings.Contains(body, "read-job") {
				t.Errorf("403 came from the read-job check, not the tab gate")
			}
			for _, m := range tt.markers {
				if strings.Contains(body, m) {
					t.Errorf("forbidden body contains %q", m)
				}
			}
		})
		t.Run(tt.name+" allowed with capability", func(t *testing.T) {
			code, body := get(t, tt.path, fmt.Sprintf("allow-%d", i))
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", code, body)
			}
			if strings.Contains(body, "Required capability") {
				t.Errorf("granted token saw a forbidden page")
			}
			if tt.positiveMarkers {
				for _, m := range tt.markers {
					if !strings.Contains(body, m) {
						t.Errorf("body missing %q", m)
					}
				}
			}
		})
	}
}
