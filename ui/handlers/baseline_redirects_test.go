package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newBaselineRedirectRouter serves an otherwise empty cluster that holds two
// variables whose paths begin with the segments the Nomad 1.6.5 UI used as
// route prefixes, so the tests can show those variables stay reachable.
func newBaselineRedirectRouter(t *testing.T) *Router {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/var/var/real", "/v1/var/path/real":
			w.Header().Set("Content-Type", "application/json")
			path := strings.TrimPrefix(r.URL.Path, "/v1/var/")
			_, _ = w.Write([]byte(`{"Namespace":"default","Path":"` + path + `","Items":{"key":"value"},"CreateIndex":1,"ModifyIndex":1}`))
		default:
			serveEmptyRouteContractBackend(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	return newRouterForBackend(t, backend.URL)
}

func TestBaselineURLRedirects(t *testing.T) {
	router := newBaselineRedirectRouter(t)

	for _, tc := range []struct {
		name     string
		method   string
		path     string
		location string
	}{
		{name: "csi index", path: "/ui/csi", location: "/ui/csi/volumes"},
		{name: "csi index keeps region", path: "/ui/csi?region=eu", location: "/ui/csi/volumes?region=eu"},
		{name: "csi index head", method: http.MethodHead, path: "/ui/csi", location: "/ui/csi/volumes"},
		{name: "optimize", path: "/ui/optimize", location: "/ui/jobs"},
		{name: "optimize keeps scope", path: "/ui/optimize?namespace=x&region=y", location: "/ui/jobs?namespace=x&region=y"},
		{name: "optimize head", method: http.MethodHead, path: "/ui/optimize", location: "/ui/jobs"},

		{name: "task group", path: "/ui/jobs/web@default/cache", location: "/ui/jobs/web/taskgroups/cache?namespace=default"},
		{name: "task group head", method: http.MethodHead, path: "/ui/jobs/web@default/cache", location: "/ui/jobs/web/taskgroups/cache?namespace=default"},
		{name: "task group namespace beats query", path: "/ui/jobs/web@team-a/cache?namespace=other&region=eu", location: "/ui/jobs/web/taskgroups/cache?namespace=team-a&region=eu"},
		{name: "task group of child job with escaped slash", path: "/ui/jobs/batch%2Fdispatch-1-abc@default/work", location: "/ui/jobs/batch%2Fdispatch-1-abc/taskgroups/work?namespace=default"},
		{name: "task group of child job with literal slash", path: "/ui/jobs/batch/periodic-1700000000@default/work", location: "/ui/jobs/batch%2Fperiodic-1700000000/taskgroups/work?namespace=default"},
		{name: "task group name with escaped characters", path: "/ui/jobs/web@default/my%20group%2Fone", location: "/ui/jobs/web/taskgroups/my%20group%2Fone?namespace=default"},
		{name: "job ID containing @", path: "/ui/jobs/a@b@team-a/cache", location: "/ui/jobs/a@b/taskgroups/cache?namespace=team-a"},
		// Wander serves plan and run as POST-only actions, so a GET for them
		// never worked; the baseline reads the segment as a group name.
		{name: "group named plan", path: "/ui/jobs/web@default/plan", location: "/ui/jobs/web/taskgroups/plan?namespace=default"},
		{name: "group named run", path: "/ui/jobs/web@default/run", location: "/ui/jobs/web/taskgroups/run?namespace=default"},
		{name: "group named dispatch is the dispatch route", path: "/ui/jobs/batch@team-a/dispatch", location: "/ui/jobs/batch?namespace=team-a"},
		{name: "dispatch keeps region", path: "/ui/jobs/batch@default/dispatch?region=eu", location: "/ui/jobs/batch?namespace=default&region=eu"},

		{name: "variable", path: "/ui/variables/var/nomad/jobs/web@team-a", location: "/ui/variables/nomad%2Fjobs%2Fweb?namespace=team-a"},
		{name: "variable head", method: http.MethodHead, path: "/ui/variables/var/app@default", location: "/ui/variables/app?namespace=default"},
		{name: "variable escaped", path: "/ui/variables/var/app%2Fconfig@default", location: "/ui/variables/app%2Fconfig?namespace=default"},
		{name: "variable edit", path: "/ui/variables/var/app/config@default/edit", location: "/ui/variables/app%2Fconfig?namespace=default"},
		{name: "variable keeps region", path: "/ui/variables/var/app@default?region=eu", location: "/ui/variables/app?namespace=default&region=eu"},
		// The baseline UI reads a variable ID without @ as one in the default
		// namespace. Wander first looks for a variable at the whole path.
		{name: "variable without namespace and no Wander variable", path: "/ui/variables/var/app/config", location: "/ui/variables/app%2Fconfig?namespace=default"},
		{name: "path", path: "/ui/variables/path/nomad/jobs", location: "/ui/variables?search=nomad%2Fjobs&view=tree"},
		{name: "path keeps scope", path: "/ui/variables/path/app?namespace=team-a&region=eu", location: "/ui/variables?namespace=team-a&region=eu&search=app&view=tree"},
		{name: "path root", path: "/ui/variables/path", location: "/ui/variables?view=tree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(method, tc.path, nil))
			if response.Code != http.StatusFound {
				t.Fatalf("%s %s status = %d, want 302; body: %s", method, tc.path, response.Code, response.Body.String())
			}
			if got := response.Header().Get("Location"); got != tc.location {
				t.Fatalf("%s %s location = %q, want %q", method, tc.path, got, tc.location)
			}
		})
	}
}

// TestBaselineURLRedirectsLeaveWanderRoutesAlone pins the URLs that already
// meant something in Wander. A redirect for any of them would break a working
// link, so each must reach its own handler.
func TestBaselineURLRedirectsLeaveWanderRoutesAlone(t *testing.T) {
	router := newBaselineRedirectRouter(t)

	for _, tc := range []struct {
		name   string
		method string
		path   string
		status int
	}{
		// In the 1.6.5 router the job tabs are static segments, which win over
		// the dynamic task-group segment, so a group named like a tab is only
		// reachable through Wander's /taskgroups/{group} route. Wander's own
		// overview tab follows the same rule.
		{name: "allocations tab", path: "/ui/jobs/web@default/allocations", status: http.StatusNotFound},
		{name: "definition tab", path: "/ui/jobs/web@default/definition", status: http.StatusNotFound},
		{name: "versions tab", path: "/ui/jobs/web@default/versions", status: http.StatusNotFound},
		{name: "deployments tab", path: "/ui/jobs/web@default/deployments", status: http.StatusNotFound},
		{name: "evaluations tab", path: "/ui/jobs/web@default/evaluations", status: http.StatusNotFound},
		{name: "services tab", path: "/ui/jobs/web@default/services", status: http.StatusNotFound},
		{name: "variables tab", path: "/ui/jobs/web@default/variables", status: http.StatusNotFound},
		{name: "clients tab", path: "/ui/jobs/web@default/clients", status: http.StatusNotFound},
		{name: "overview tab", path: "/ui/jobs/web@default/overview", status: http.StatusNotFound},
		{name: "job page", path: "/ui/jobs/web@default", status: http.StatusNotFound},
		{name: "child job without namespace", path: "/ui/jobs/batch/dispatch-1-abc", status: http.StatusNotFound},
		{name: "child job tab without namespace", path: "/ui/jobs/batch/dispatch-1-abc/allocations", status: http.StatusNotFound},
		{name: "invalid namespace", path: "/ui/jobs/web@team_a/cache", status: http.StatusNotFound},
		{name: "trailing slash", path: "/ui/jobs/web@default/cache/", status: http.StatusNotFound},
		{name: "dot group", path: "/ui/jobs/web@default/%2E%2E", status: http.StatusNotFound},
		{name: "task group route", path: "/ui/jobs/web@default/taskgroups/cache", status: http.StatusBadGateway},
		{name: "task group route with namespace query", path: "/ui/jobs/web/taskgroups/cache?namespace=default", status: http.StatusBadGateway},
		{name: "allocations poll", path: "/ui/jobs/web@default/allocations/poll", status: http.StatusOK},
		{name: "task group post", method: http.MethodPost, path: "/ui/jobs/web@default/cache", status: http.StatusMethodNotAllowed},
		{name: "plan post", method: http.MethodPost, path: "/ui/jobs/web@default/plan", status: http.StatusBadRequest},

		{name: "variable whose path begins var", path: "/ui/variables/var/real", status: http.StatusOK},
		{name: "variable whose path begins path", path: "/ui/variables/path/real", status: http.StatusOK},
		{name: "variable with invalid namespace", path: "/ui/variables/var/app@team_a", status: http.StatusNotFound},
		{name: "variable with invalid path", path: "/ui/variables/var/app%20config@default", status: http.StatusNotFound},
		{name: "variable delete", method: http.MethodDelete, path: "/ui/variables/var/app@default", status: http.StatusBadRequest},
		{name: "missing variable", path: "/ui/variables/missing", status: http.StatusNotFound},

		{name: "csi volumes", path: "/ui/csi/volumes", status: http.StatusOK},
		{name: "csi trailing slash", path: "/ui/csi/", status: http.StatusNotFound},
		{name: "csi post", method: http.MethodPost, path: "/ui/csi", status: http.StatusMethodNotAllowed},
		{name: "optimize post", method: http.MethodPost, path: "/ui/optimize", status: http.StatusMethodNotAllowed},
		{name: "optimize trailing slash", path: "/ui/optimize/", status: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			request := httptest.NewRequest(method, tc.path, nil)
			request.Header.Set("Sec-Fetch-Site", "same-origin")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if location := response.Header().Get("Location"); location != "" {
				t.Fatalf("%s %s redirected to %q, want it served in place", method, tc.path, location)
			}
			assertRouteStatus(t, response, method, tc.path, tc.status)
		})
	}
}

func TestParseBaselineJobPath(t *testing.T) {
	for _, tc := range []struct {
		path      string
		jobID     string
		namespace string
		segment   string
		ok        bool
	}{
		{path: "/ui/jobs/web@default/cache", jobID: "web", namespace: "default", segment: "cache", ok: true},
		{path: "/ui/jobs/a%2Fb@ns-1/c%2Fd", jobID: "a/b", namespace: "ns-1", segment: "c/d", ok: true},
		{path: "/ui/jobs/a/b@ns-1/c", jobID: "a/b", namespace: "ns-1", segment: "c", ok: true},
		{path: "/ui/jobs/web@default"},
		{path: "/ui/jobs/web/cache"},
		{path: "/ui/jobs/@default/cache"},
		{path: "/ui/jobs/web@/cache"},
		{path: "/ui/jobs/web@default/"},
		{path: "/ui/jobs/web@default/a/b"},
		{path: "/ui/jobs/web@default/%zz"},
		{path: "/ui/jobs/web@default/."},
		{path: "/ui/jobs/..@default/cache"},
		{path: "/ui/clients/web@default/cache"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			jobID, namespace, segment, ok := parseBaselineJobPath(tc.path)
			if ok != tc.ok || jobID != tc.jobID || namespace != tc.namespace || segment != tc.segment {
				t.Fatalf("parseBaselineJobPath(%q) = (%q, %q, %q, %t), want (%q, %q, %q, %t)",
					tc.path, jobID, namespace, segment, ok, tc.jobID, tc.namespace, tc.segment, tc.ok)
			}
		})
	}
}
