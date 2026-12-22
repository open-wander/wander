package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// serviceHealthBackend serves registrations for service "web" across two
// namespaces and per-allocation check results, recording the namespace each
// checks read was scoped to.
type serviceHealthBackend struct {
	mu         sync.Mutex
	checkReads map[string]string
	server     *httptest.Server
}

const serviceHealthRegistrations = `[
	{"ServiceName":"web","Namespace":"default","JobID":"example","AllocID":"alloc-ok","NodeID":"node-1","Address":"10.0.0.1","Port":80},
	{"ServiceName":"web","Namespace":"default","JobID":"example","AllocID":"alloc-bad","NodeID":"node-1","Address":"10.0.0.1","Port":81},
	{"ServiceName":"web","Namespace":"default","JobID":"example","AllocID":"alloc-pend","NodeID":"node-1","Address":"10.0.0.1","Port":82},
	{"ServiceName":"web","Namespace":"default","JobID":"example","AllocID":"alloc-403","NodeID":"node-1","Address":"10.0.0.1","Port":83},
	{"ServiceName":"web","Namespace":"default","JobID":"example","AllocID":"alloc-500","NodeID":"node-1","Address":"10.0.0.1","Port":84},
	{"ServiceName":"web","Namespace":"default","JobID":"example","AllocID":"alloc-none","NodeID":"node-1","Address":"10.0.0.1","Port":85},
	{"ServiceName":"web","Namespace":"team-b","JobID":"other","AllocID":"alloc-ns","NodeID":"node-2","Address":"10.0.0.2","Port":80}
]`

func checkResult(id, service, status, output string) string {
	return fmt.Sprintf(`%q:{"ID":%q,"Check":"alive","Service":%q,"Mode":"healthiness","Status":%q,"Output":%q,"Timestamp":1700000000}`, id, id, service, status, output)
}

var serviceHealthChecks = map[string]string{
	"alloc-ok":   `{` + checkResult("a", "web", "success", "") + `,` + checkResult("b", "web", "success", "") + `}`,
	"alloc-bad":  `{` + checkResult("a", "web", "success", "") + `,` + checkResult("b", "web", "failure", "<b>refused</b>") + `}`,
	"alloc-pend": `{` + checkResult("a", "web", "pending", "") + `}`,
	"alloc-none": `{` + checkResult("a", "other-service", "failure", "") + `}`,
	"alloc-ns":   `{` + checkResult("a", "web", "success", "") + `}`,
}

func newServiceHealthBackend(t *testing.T) *serviceHealthBackend {
	t.Helper()
	backend := &serviceHealthBackend{checkReads: map[string]string{}}
	backend.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/v1/service/web":
			_, _ = w.Write([]byte(serviceHealthRegistrations))
		case path == "/v1/services":
			_, _ = w.Write([]byte(`[{"Namespace":"default","Services":[{"ServiceName":"web","Tags":["a"]}]},{"Namespace":"team-b","Services":[{"ServiceName":"web"}]}]`))
		case path == "/v1/job/example/services":
			_, _ = w.Write([]byte(serviceHealthRegistrations))
		case strings.HasPrefix(path, "/v1/client/allocation/") && strings.HasSuffix(path, "/checks"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/client/allocation/"), "/checks")
			if r.Header.Get("X-Nomad-Token") != "browser-token" {
				t.Errorf("checks read for %s lacks the browser token", id)
			}
			backend.mu.Lock()
			backend.checkReads[id] = r.URL.Query().Get("namespace")
			backend.mu.Unlock()
			switch id {
			case "alloc-403":
				http.Error(w, "Permission denied", http.StatusForbidden)
			case "alloc-500":
				http.Error(w, "client unreachable", http.StatusInternalServerError)
			default:
				_, _ = w.Write([]byte(serviceHealthChecks[id]))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.server.Close)
	return backend
}

func serveServiceHealth(t *testing.T, backend *serviceHealthBackend, target string, htmx bool) string {
	t.Helper()
	handler := newJobsTestHandler(t, backend.server.URL)
	request := requestWithToken(http.MethodGet, target)
	if htmx {
		request.Header.Set(HXRequest, "true")
	}
	response := httptest.NewRecorder()
	(&ServicesHandler{handler: handler}).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("%s status = %d, body: %s", target, response.Code, response.Body.String())
	}
	return response.Body.String()
}

func wantHealthCells(t *testing.T, body string, want map[string]string) {
	t.Helper()
	for alloc, state := range want {
		marker := fmt.Sprintf(`data-check-alloc="%s" data-check-summary="%s"`, alloc, state)
		if !strings.Contains(body, marker) {
			t.Errorf("missing %s in body", marker)
		}
	}
}

var wantServiceHealthStates = map[string]string{
	"alloc-ok":   "success",
	"alloc-bad":  "failure",
	"alloc-pend": "pending",
	"alloc-403":  "denied",
	"alloc-500":  "unavailable",
	"alloc-none": "none",
	"alloc-ns":   "success",
}

func TestServiceDetailShowsCheckHealthPerRegistration(t *testing.T) {
	backend := newServiceHealthBackend(t)
	body := serveServiceHealth(t, backend, "/ui/services/web?namespace=*&region=eu", false)
	wantHealthCells(t, body, wantServiceHealthStates)
	if strings.Contains(body, "<b>refused</b>") {
		t.Error("check output must not appear raw in the compact cell")
	}
	if !strings.Contains(body, "1/2 healthy") {
		t.Errorf("expected a 1/2 healthy roll-up for the failing allocation")
	}
	// The cell links to the allocation in the registration's own namespace
	// and the request region, not whatever the browser has selected.
	for _, href := range []string{
		`href="/ui/allocations/alloc-ns?namespace=team-b&amp;region=eu"`,
		`href="/ui/allocations/alloc-ok?namespace=default&amp;region=eu"`,
	} {
		if !strings.Contains(body, href) {
			t.Errorf("missing scoped allocation link %s", href)
		}
	}
	// Each allocation is read once, scoped to its own registration namespace.
	for alloc, wantNamespace := range map[string]string{"alloc-ok": "default", "alloc-ns": "team-b", "alloc-403": "default"} {
		if got := backend.checkReads[alloc]; got != wantNamespace {
			t.Errorf("checks namespace for %s = %q, want %q", alloc, got, wantNamespace)
		}
	}
	if len(backend.checkReads) != len(wantServiceHealthStates) {
		t.Errorf("checks reads = %d, want one per allocation", len(backend.checkReads))
	}
}

func TestServiceRegistrationLinksKeepScope(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/v1/service/web" {
			http.NotFound(w, r)
			return
		}
		writeJSON(t, w, []map[string]any{
			{"ID": "r1", "ServiceName": "web", "Namespace": "team-b", "NodeID": "node-1", "JobID": "parent/dispatch-1", "AllocID": "alloc-1"},
			// Without a namespace of its own a row falls back to the request's.
			{"ID": "r2", "ServiceName": "web", "NodeID": "node-2", "JobID": "plain", "AllocID": "alloc-2"},
		})
	}))
	t.Cleanup(backend.Close)

	request := httptest.NewRequest(http.MethodGet, "/ui/services/web?namespace=team-a&region=eu", nil)
	response := httptest.NewRecorder()
	(&ServicesHandler{handler: newJobsTestHandler(t, backend.URL)}).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	assertContainsAll(t, response.Body.String(),
		`href="/ui/jobs/parent%2Fdispatch-1?namespace=team-b&amp;region=eu"`,
		`href="/ui/allocations/alloc-1?namespace=team-b&amp;region=eu" class="font-mono`,
		`href="/ui/clients/node-1?namespace=team-b&amp;region=eu"`,
		`href="/ui/jobs/plain?namespace=team-a&amp;region=eu"`,
		`href="/ui/allocations/alloc-2?namespace=team-a&amp;region=eu" class="font-mono`,
		`href="/ui/clients/node-2?namespace=team-a&amp;region=eu"`,
	)
}

func TestJobServicesTabShowsCheckHealth(t *testing.T) {
	backend := newServiceHealthBackend(t)
	handler := NewJobsHandler(newJobsTestHandler(t, backend.server.URL))
	request := requestWithToken(http.MethodGet, "/ui/jobs/example/services?namespace=*")
	component, err := handler.jobTabContent(request, "example", "services", nil)
	if err != nil {
		t.Fatalf("services tab: %v", err)
	}
	response := httptest.NewRecorder()
	if err := component.Render(request.Context(), response); err != nil {
		t.Fatalf("render: %v", err)
	}
	wantHealthCells(t, response.Body.String(), wantServiceHealthStates)
}

func TestServicesListLoadsHealthLazily(t *testing.T) {
	backend := newServiceHealthBackend(t)
	body := serveServiceHealth(t, backend, "/ui/services?namespace=*", false)
	if !strings.Contains(body, `hx-trigger="load"`) || !strings.Contains(body, "/ui/services/web/health?namespace=team-b") {
		t.Errorf("list must carry a lazy health fragment per service: %s", body)
	}
	if len(backend.checkReads) != 0 {
		t.Errorf("list render made %d checks reads, want none", len(backend.checkReads))
	}
}

func TestServiceHealthFragment(t *testing.T) {
	backend := newServiceHealthBackend(t)
	fragment := serveServiceHealth(t, backend, "/ui/services/web/health?namespace=default", true)
	if strings.Contains(fragment, "<html") {
		t.Error("fragment must not include page chrome")
	}
	// ok(2 healthy of 2) + bad(1 of 2) + pending(0 of 1); denied and unavailable instances are named.
	if !strings.Contains(fragment, `data-service-health="failure"`) {
		t.Errorf("aggregate must be failure when any instance fails: %s", fragment)
	}
	if _, ok := backend.checkReads["alloc-ns"]; ok {
		t.Error("fragment for namespace default read a team-b allocation")
	}

	team := serveServiceHealth(t, backend, "/ui/services/web/health?namespace=team-b", true)
	if !strings.Contains(team, `data-service-health="success"`) || !strings.Contains(team, "1/1 healthy") {
		t.Errorf("team-b aggregate = %s", team)
	}

	// Without htmx the fragment has no page around it, so the request goes
	// to the detail page, which shows the same health per registration.
	handler := newJobsTestHandler(t, backend.server.URL)
	response := httptest.NewRecorder()
	(&ServicesHandler{handler: handler}).ServeHTTP(response, requestWithToken(http.MethodGet, "/ui/services/web/health?namespace=team-b"))
	if response.Code != http.StatusSeeOther || !strings.HasPrefix(response.Header().Get("Location"), "/ui/services/web?namespace=team-b") {
		t.Errorf("full-page fallback = %d %q", response.Code, response.Header().Get("Location"))
	}
}

// A failed health fragment must still swap in with 200, because htmx leaves
// the placeholder in place on any other status and the row would read
// "Checking..." for ever.
func TestServiceHealthFragmentErrorPaths(t *testing.T) {
	for _, test := range []struct {
		name        string
		status      int
		body        string
		permissions *UserPermissions
		wantState   string
		wantLabel   string
	}{
		{name: "fetch failure", status: http.StatusInternalServerError, body: "boom", wantState: "unavailable", wantLabel: "Unavailable"},
		{name: "registrations read denied", status: http.StatusForbidden, body: "Permission denied", wantState: "denied", wantLabel: "Denied"},
		{name: "cluster error", status: http.StatusInternalServerError, body: "No cluster leader", wantState: "unavailable", wantLabel: "Unavailable"},
		{
			name:        "forbidden",
			permissions: aclTokenPermissions("client"),
			wantState:   "denied",
			wantLabel:   "Denied",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.status == 0 {
					t.Errorf("unexpected backend request %s", r.URL.Path)
				}
				http.Error(w, test.body, test.status)
			}))
			t.Cleanup(backend.Close)

			request := requestWithToken(http.MethodGet, "/ui/services/web/health?namespace=default")
			request.Header.Set(HXRequest, "true")
			if test.permissions != nil {
				request = request.WithContext(WithPermissions(request.Context(), test.permissions))
			}
			response := httptest.NewRecorder()
			(&ServicesHandler{handler: newJobsTestHandler(t, backend.URL)}).ServeHTTP(response, request)

			body := response.Body.String()
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", response.Code, body)
			}
			if !strings.Contains(body, fmt.Sprintf(`data-service-health="%s"`, test.wantState)) || !strings.Contains(body, test.wantLabel) {
				t.Errorf("want %s badge, got: %s", test.wantState, body)
			}
			if strings.Contains(body, "<html") {
				t.Error("fragment must not include page chrome")
			}
		})
	}
}
