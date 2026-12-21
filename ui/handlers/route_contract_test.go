package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var topLevelPageContracts = []string{
	"/ui/jobs",
	"/ui/jobs/run",
	"/ui/jobs/run/templates",
	"/ui/jobs/run/templates/new",
	"/ui/jobs/run/templates/manage",
	"/ui/allocations",
	"/ui/clients",
	"/ui/servers",
	"/ui/services",
	"/ui/topology",
	"/ui/variables",
	"/ui/variables/new",
	"/ui/namespaces",
	"/ui/access-control",
	"/ui/access-control/policies",
	"/ui/access-control/policies/new",
	"/ui/access-control/tokens",
	"/ui/access-control/tokens/new",
	"/ui/access-control/roles",
	"/ui/access-control/roles/new",
	"/ui/policies",
	"/ui/tokens",
	"/ui/tokens/new",
	"/ui/roles",
	"/ui/roles/new",
	"/ui/csi/plugins",
	"/ui/csi/volumes",
	"/ui/host-volumes",
	"/ui/settings",
	"/ui/settings/tokens",
	"/ui/evaluations",
	"/ui/deployments",
}

func TestTopLevelPageRouteContracts(t *testing.T) {
	router, closeBackend := newRouteContractRouter(t)
	defer closeBackend()

	for _, path := range topLevelPageContracts {
		path := path
		t.Run(path, func(t *testing.T) {
			wantStatus := topLevelPageStatus(path)
			for _, htmx := range []bool{false, true} {
				mode := "full page"
				if htmx {
					mode = "HTMX"
				}
				t.Run(mode, func(t *testing.T) {
					request := httptest.NewRequest(http.MethodGet, path, nil)
					if htmx {
						request.Header.Set("HX-Request", "true")
					}
					response := httptest.NewRecorder()
					router.ServeHTTP(response, request)
					assertRouteStatus(t, response, http.MethodGet, path, wantStatus)
					hasDocument := strings.Contains(strings.ToLower(response.Body.String()), "<!doctype html")
					if hasDocument == htmx {
						t.Fatalf("GET %s HTMX=%t document shell = %t, want %t", path, htmx, hasDocument, !htmx)
					}
				})
			}
		})
	}
}

func TestTopLevelDataRoutesDistinguishUnavailableBackend(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/acl/token/self" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"AccessorID":"route-contract","SecretID":"browser-token","Type":"management"}`))
			return
		}
		http.Error(w, "backend unavailable", http.StatusServiceUnavailable)
	}))
	defer backend.Close()

	t.Setenv("WANDER_ADDR", backend.URL)
	getTokenCache().Clear()
	router := NewRouter(newJobsTestHandler(t, backend.URL))
	paths := []string{
		"/ui/search?q=example",
		"/ui/jobs",
		"/ui/jobs/run/templates",
		"/ui/jobs/run/templates/manage",
		"/ui/allocations",
		"/ui/clients",
		"/ui/servers",
		"/ui/services",
		"/ui/topology",
		"/ui/variables",
		"/ui/namespaces",
		"/ui/access-control",
		"/ui/access-control/policies",
		"/ui/access-control/tokens",
		"/ui/access-control/roles",
		"/ui/csi/plugins",
		"/ui/csi/volumes",
		"/ui/host-volumes",
		"/ui/evaluations",
		"/ui/deployments",
	}

	for _, path := range paths {
		path := path
		t.Run(path, func(t *testing.T) {
			for _, htmx := range []bool{false, true} {
				request := httptest.NewRequest(http.MethodGet, path, nil)
				if htmx {
					request.Header.Set("HX-Request", "true")
				}
				request.Header.Set(XNomadToken, "browser-token")
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				body := strings.ToLower(response.Body.String())
				if response.Code < http.StatusInternalServerError &&
					!strings.Contains(body, "unavailable") &&
					!strings.Contains(body, "unable to") &&
					!strings.Contains(body, "failed to") {
					t.Fatalf("GET %s HTMX=%t hid backend failure with status %d", path, htmx, response.Code)
				}
			}
		})
	}
}

func TestNamespaceJobCountsDistinguishUnavailableFromZero(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v1/namespaces":
			_, _ = w.Write([]byte(`[{"Name":"team-a"}]`))
		case "/v1/jobs":
			http.Error(w, "backend unavailable", http.StatusServiceUnavailable)
		case "/v1/regions":
			_, _ = w.Write([]byte(`["global"]`))
		default:
			http.NotFound(w, request)
		}
	}))
	defer backend.Close()

	request := httptest.NewRequest(http.MethodGet, "/ui/namespaces", nil)
	response := httptest.NewRecorder()
	NewNamespacesHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Job count unavailable") {
		t.Fatalf("namespace partial failure status = %d; body: %s", response.Code, response.Body.String())
	}
}

func TestTopLevelRoutesRejectUnsupportedMethods(t *testing.T) {
	router, closeBackend := newRouteContractRouter(t)
	defer closeBackend()

	assertRoutesHaveStatus(t, router, http.MethodPatch, http.StatusMethodNotAllowed, topLevelPageContracts)
}

func TestActionRoutesRejectUnsupportedMethods(t *testing.T) {
	router := NewRouter(NewHandler(nil))
	assertRoutesHaveStatus(t, router, http.MethodGet, http.StatusMethodNotAllowed, []string{
		"/api/jobs/example/stop",
		"/api/namespace/select",
		"/api/region/select",
		"/api/clients/example/eligibility",
		"/api/deployments/example/fail",
		"/api/v1/auth/clear-cache",
		"/ui/settings/oidc",
	})

	response := httptest.NewRecorder()
	tokenInfo := httptest.NewRequest(http.MethodPost, "/api/v1/auth/token-info", nil)
	tokenInfo.Header.Set("Sec-Fetch-Site", "same-origin")
	router.ServeHTTP(response, tokenInfo)
	assertRouteStatus(t, response, http.MethodPost, "/api/v1/auth/token-info", http.StatusMethodNotAllowed)
}

func TestDynamicUIRoutesRejectUnsupportedMethods(t *testing.T) {
	router := NewRouter(NewHandler(nil))
	assertRoutesHaveStatus(t, router, http.MethodPatch, http.StatusMethodNotAllowed, []string{
		"/ui/",
		"/ui/static/css/output.css",
		"/ui/search",
		"/ui/jobs/example",
		"/ui/jobs/example/plan",
		"/ui/jobs/example/run",
		"/ui/jobs/example/taskgroups/web/scale",
		"/ui/jobs/example/versions/1/revert",
		"/ui/allocations/example",
		"/ui/allocations/example/restart",
		"/ui/allocations/example/stop",
		"/ui/clients/example",
		"/ui/clients/example/monitor",
		"/ui/clients/example/monitor/stream",
		"/ui/clients/example/drain",
		"/ui/clients/example/drain/cancel",
		"/ui/clients/example/metadata",
		"/ui/clients/example/stats",
		"/ui/servers/example",
		"/ui/servers/example/monitor",
		"/ui/servers/example/monitor/stream",
		"/ui/services/example",
		"/ui/services/example/health",
		"/ui/topology/data",
		"/ui/variables/example",
		"/ui/access-control/policies/example",
		"/ui/access-control/tokens/example",
		"/ui/access-control/roles/example",
		"/ui/policies/example",
		"/ui/tokens/example",
		"/ui/roles/example",
		"/ui/csi",
		"/ui/csi/volumes/example",
		"/ui/csi/plugins/example",
		"/ui/csi/plugins/example/allocations",
		"/ui/host-volumes/example",
		"/ui/host-volumes/create",
		"/ui/host-volumes/register",
		"/ui/host-volumes/example/edit",
		"/ui/host-volumes/example/delete",
		"/ui/host-volumes/example/claims/claim/delete",
		"/ui/settings/token",
		"/ui/evaluations/example",
		"/ui/deployments/example",
	})
}

func TestHostVolumeActionRoutesAcceptOnlyTheirMethods(t *testing.T) {
	router := NewRouter(NewHandler(nil))
	// Pages that only read answer a post with 405; the action endpoints that
	// only write answer a get with 405.
	assertRoutesHaveStatus(t, router, http.MethodPost, http.StatusMethodNotAllowed, []string{"/ui/host-volumes", "/ui/host-volumes/example"})
	assertRoutesHaveStatus(t, router, http.MethodGet, http.StatusMethodNotAllowed, []string{
		"/ui/host-volumes/example/delete",
		"/ui/host-volumes/example/claims/claim/delete",
	})
}

func TestUIHomeRedirectContract(t *testing.T) {
	response := httptest.NewRecorder()
	NewRouter(NewHandler(nil)).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ui/", nil))
	if response.Code != http.StatusFound {
		t.Fatalf("GET /ui/ status = %d, want 302", response.Code)
	}
	if location := response.Header().Get("Location"); location != "/ui/jobs" {
		t.Fatalf("GET /ui/ location = %q, want /ui/jobs", location)
	}
}

func TestSearchRouteIsAlwaysAPartial(t *testing.T) {
	router := NewRouter(NewHandler(nil))
	for _, htmx := range []bool{false, true} {
		request := httptest.NewRequest(http.MethodGet, "/ui/search?q=", nil)
		if htmx {
			request.Header.Set("HX-Request", "true")
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("search HTMX=%t status = %d, want 200", htmx, response.Code)
		}
		if strings.Contains(strings.ToLower(response.Body.String()), "<!doctype html") {
			t.Fatalf("search HTMX=%t unexpectedly returned a document shell", htmx)
		}
	}
}

func TestUnknownRoutesReturnNotFound(t *testing.T) {
	router := NewRouter(NewHandler(nil))
	assertRoutesHaveStatus(t, router, http.MethodGet, http.StatusNotFound, []string{
		"/ui/not-a-route",
		"/ui/clients/example/monitor/not-a-route",
		"/ui/servers/example/monitor/not-a-route",
		"/ui/services/name/extra",
		"/ui/topology/extra",
		"/ui/host-volumes/example/unknown",
		"/ui/host-volumes/example/edit/extra",
		"/ui/host-volumes/example/claims/claim",
		"/ui/host-volumes/example/claims/claim/delete/extra",
		"/ui/settings/not-a-route",
		"/ui/settings/not-a-route/token",
		"/ui/access-control/not-a-route",
		"/api/jobs/example/not-an-action",
		"/api/namespace/not-an-action",
		"/api/region/not-an-action",
		"/api/clients/example/not-an-action",
		"/api/deployments/example/not-an-action",
	})
}

func TestEditionOnlyRoutesRemainAbsent(t *testing.T) {
	router := NewRouter(NewHandler(nil))
	assertRoutesHaveStatus(t, router, http.MethodGet, http.StatusNotFound, []string{
		"/ui/optimize",
		"/ui/recommendations",
		"/ui/namespaces/new",
		"/ui/namespaces/default/edit",
	})
}

func TestMissingDynamicResourcesHaveTruthfulStatus(t *testing.T) {
	router, closeBackend := newRouteContractRouter(t)
	defer closeBackend()

	for _, contract := range []struct {
		path       string
		wantStatus int
	}{
		{path: "/ui/jobs/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/allocations/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/clients/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/servers/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/services/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/variables/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/access-control/policies/missing", wantStatus: http.StatusForbidden},
		{path: "/ui/access-control/tokens/missing", wantStatus: http.StatusForbidden},
		{path: "/ui/access-control/roles/missing", wantStatus: http.StatusForbidden},
		{path: "/ui/policies/missing", wantStatus: http.StatusForbidden},
		{path: "/ui/tokens/missing", wantStatus: http.StatusForbidden},
		{path: "/ui/roles/missing", wantStatus: http.StatusForbidden},
		{path: "/ui/csi/volumes/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/csi/plugins/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/host-volumes/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/evaluations/missing", wantStatus: http.StatusNotFound},
		{path: "/ui/deployments/missing", wantStatus: http.StatusNotFound},
	} {
		t.Run(contract.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, contract.path, nil))
			assertRouteStatus(t, response, http.MethodGet, contract.path, contract.wantStatus)
		})
	}
}

func topLevelPageStatus(path string) int {
	if strings.HasPrefix(path, aclBasePath) || path == legacyPoliciesPath || strings.HasPrefix(path, legacyTokensPath) || strings.HasPrefix(path, legacyRolesPath) {
		return http.StatusForbidden
	}
	return http.StatusOK
}

func newRouteContractRouter(t *testing.T) (*Router, func()) {
	t.Helper()
	backend := newEmptyRouteContractBackend(t)
	return newRouterForBackend(t, backend.URL), backend.Close
}

// newRouterForBackend builds the full UI router against a test backend, with
// no cached token state from an earlier test.
func newRouterForBackend(t *testing.T, backendURL string) *Router {
	t.Helper()
	t.Setenv("WANDER_ADDR", backendURL)
	getTokenCache().Clear()
	return NewRouter(newJobsTestHandler(t, backendURL))
}

func assertRouteStatus(t *testing.T, response *httptest.ResponseRecorder, method, path string, wantStatus int) {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("%s %s status = %d, want %d; body: %s", method, path, response.Code, wantStatus, response.Body.String())
	}
}

func assertRoutesHaveStatus(t *testing.T, router *Router, method string, wantStatus int, paths []string) {
	t.Helper()
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(method, path, nil)
			// Same-origin, so the cross-site write gate passes and the route's
			// own method handling is what is asserted.
			request.Header.Set("Sec-Fetch-Site", "same-origin")
			router.ServeHTTP(response, request)
			assertRouteStatus(t, response, method, path, wantStatus)
		})
	}
}

func newEmptyRouteContractBackend(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(serveEmptyRouteContractBackend))
}

// serveEmptyRouteContractBackend answers every list read with an empty result
// and every single-object read with 404, as a cluster with no workloads would.
func serveEmptyRouteContractBackend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/jobs", "/v1/allocations", "/v1/nodes", "/v1/services",
		"/v1/namespaces", "/v1/regions", "/v1/vars", "/v1/acl/policies",
		"/v1/plugins", "/v1/volumes", "/v1/volumes/claims", "/v1/evaluations", "/v1/deployments":
		_, _ = w.Write([]byte(`[]`))
	case "/v1/agent/members":
		_, _ = w.Write([]byte(`{"ServerName":"","ServerRegion":"global","ServerDC":"dc1","Members":[]}`))
	case "/v1/status/leader":
		_, _ = w.Write([]byte(`""`))
	case "/v1/acl/token/self":
		http.Error(w, "ACL support disabled", http.StatusBadRequest)
	default:
		http.NotFound(w, r)
	}
}
