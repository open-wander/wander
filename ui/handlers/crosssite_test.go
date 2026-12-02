package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const crossSiteRefusal = "Cross-site request refused"

func TestSameOriginWrite(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"cross-site is refused", map[string]string{"Sec-Fetch-Site": "cross-site"}, false},
		{"cross-site is refused even with htmx", map[string]string{"Sec-Fetch-Site": "cross-site", "HX-Request": "true"}, false},
		{"cross-site is refused even with a matching origin", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "http://wander.test"}, false},
		{"same-origin is accepted", map[string]string{"Sec-Fetch-Site": "same-origin"}, true},
		{"htmx without fetch metadata is accepted", map[string]string{"HX-Request": "true"}, true},
		{"matching origin is accepted", map[string]string{"Origin": "http://wander.test"}, true},
		{"foreign origin without htmx is refused", map[string]string{"Origin": "http://evil.test"}, false},
		{"foreign origin with same-site is refused", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "http://evil.test"}, false},
		{"same-site with htmx is accepted", map[string]string{"Sec-Fetch-Site": "same-site", "HX-Request": "true"}, true},
		{"no headers is refused", nil, false},
		{"malformed origin is refused", map[string]string{"Origin": "://bad"}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "http://wander.test/ui/variables", nil)
			for name, value := range test.headers {
				request.Header.Set(name, value)
			}
			if got := sameOriginWrite(request); got != test.want {
				t.Errorf("sameOriginWrite = %v, want %v", got, test.want)
			}
		})
	}
}

// crossSiteWriteRoutes lists every UI route that accepts a POST, PUT or
// DELETE, including the htmx action routes mounted under /api/ and the fetch
// calls of the editor scripts. A new write route must be added here.
var crossSiteWriteRoutes = []string{
	"/ui/jobs/run",
	"/ui/jobs/_new/plan",
	"/ui/jobs/_new/run",
	"/ui/jobs/example/plan",
	"/ui/jobs/example/run",
	"/ui/jobs/example/taskgroups/web/scale",
	"/ui/jobs/example/versions/1/revert",
	"/ui/jobs/run/templates/new",
	"/ui/jobs/run/templates/manage/example",
	"/ui/allocations/example/restart",
	"/ui/allocations/example/stop",
	"/ui/clients/example/drain",
	"/ui/clients/example/eligibility",
	"/ui/clients/example/metadata",
	"/ui/variables",
	"/ui/variables/new",
	"/ui/variables/path/example",
	"/ui/access-control/policies",
	"/ui/access-control/policies/example",
	"/ui/access-control/tokens",
	"/ui/access-control/tokens/example",
	"/ui/access-control/roles",
	"/ui/access-control/roles/example",
	"/ui/settings/token",
	"/ui/settings/oidc",
	"/ui/host-volumes",
	"/ui/host-volumes/create",
	"/ui/host-volumes/register",
	"/ui/host-volumes/example/edit",
	"/ui/host-volumes/example/delete",
	"/ui/host-volumes/example/claims/claim/delete",
	"/api/jobs/example/stop",
	"/api/namespace/select",
	"/api/region/select",
	"/api/clients/example/eligibility",
	"/api/deployments/example/fail",
	"/api/v1/auth/clear-cache",
}

// crossSiteRouter returns a router whose backend counts every request it gets.
func crossSiteRouter(t *testing.T) (*Router, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(backend.Close)
	t.Setenv("WANDER_ADDR", backend.URL)
	getTokenCache().Clear()
	return NewRouter(newJobsTestHandler(t, backend.URL)), &calls
}

func TestWriteRoutesRefuseCrossSiteRequests(t *testing.T) {
	refused := []struct {
		name    string
		headers map[string]string
	}{
		{"sec-fetch-site cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"foreign origin without htmx", map[string]string{"Origin": "http://evil.test"}},
		{"htmx from a cross-site context", map[string]string{"Sec-Fetch-Site": "cross-site", "HX-Request": "true"}},
	}
	for _, path := range crossSiteWriteRoutes {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			for _, test := range refused {
				t.Run(method+" "+path+" "+test.name, func(t *testing.T) {
					router, calls := crossSiteRouter(t)
					request := httptest.NewRequest(method, "http://wander.test"+path, nil)
					for name, value := range test.headers {
						request.Header.Set(name, value)
					}
					response := httptest.NewRecorder()
					router.ServeHTTP(response, request)
					if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), crossSiteRefusal) {
						t.Fatalf("status = %d, body = %q, want 403 %q", response.Code, response.Body.String(), crossSiteRefusal)
					}
					if got := calls.Load(); got != 0 {
						t.Errorf("backend received %d requests, want 0", got)
					}
				})
			}
		}
	}
}

func TestWriteRoutesAcceptSameOriginRequests(t *testing.T) {
	accepted := []struct {
		name    string
		headers map[string]string
	}{
		{"same-origin", map[string]string{"Sec-Fetch-Site": "same-origin"}},
		{"htmx", map[string]string{"HX-Request": "true"}},
		{"matching origin", map[string]string{"Origin": "http://wander.test"}},
	}
	for _, path := range crossSiteWriteRoutes {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			for _, test := range accepted {
				t.Run(method+" "+path+" "+test.name, func(t *testing.T) {
					router, _ := crossSiteRouter(t)
					request := httptest.NewRequest(method, "http://wander.test"+path, nil)
					for name, value := range test.headers {
						request.Header.Set(name, value)
					}
					response := httptest.NewRecorder()
					router.ServeHTTP(response, request)
					if strings.Contains(response.Body.String(), crossSiteRefusal) {
						t.Fatalf("status = %d: the cross-site gate refused a same-origin request", response.Code)
					}
				})
			}
		}
	}
}

func TestCrossSiteReadsAreUnaffected(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			router, _ := crossSiteRouter(t)
			request := httptest.NewRequest(method, "http://wander.test/ui/search?q=", nil)
			request.Header.Set("Sec-Fetch-Site", "cross-site")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if strings.Contains(response.Body.String(), crossSiteRefusal) {
				t.Fatalf("%s was refused as cross-site", method)
			}
		})
	}
}

func TestRouterHandlerKeepsTheCrossSiteGate(t *testing.T) {
	router, calls := crossSiteRouter(t)
	request := httptest.NewRequest(http.MethodPost, "http://wander.test/ui/variables", nil)
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	router.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || calls.Load() != 0 {
		t.Fatalf("status = %d, backend calls = %d, want 403 and 0", response.Code, calls.Load())
	}
}
