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

	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

const allocationChecksJobWithServices = `{"TaskGroups":[{"Name":"web",
	"Services":[
		{"Name":"web","Provider":"nomad","Checks":[{"Name":"alive","Type":"http"},{"Name":"alive-tcp","Type":"tcp"}]},
		{"Name":"legacy","Provider":"consul","Checks":[{"Name":"legacy-tcp","Type":"tcp"}]},
		{"Name":"unchecked","Provider":"consul"}
	],
	"Tasks":[{"Name":"app","Services":[
		{"Name":"api","Provider":"nomad","TaskName":"app","Checks":[{"Name":"ready","Type":"script"}]},
		{"Name":"admin","TaskName":"app","Checks":[{"Name":"admin-http","Type":"http"}]}
	]}]
}]}`

const allocationChecksResults = `{
	"c1":{"ID":"c1","Check":"alive","Group":"web","Mode":"healthiness","Output":"<script>alert(1)</script> refused","Service":"web","Status":"failure","StatusCode":500,"Timestamp":1700000000},
	"c2":{"ID":"c2","Check":"ready","Group":"web","Task":"app","Mode":"readiness","Output":"ok","Service":"api","Status":"success","Timestamp":1700000005},
	"c3":{"ID":"c3","Check":"alive-tcp","Group":"web","Mode":"healthiness","Service":"web","Status":"pending","Timestamp":0}
}`

type allocationChecksFixture struct {
	clientStatus string
	job          string
	checksStatus int
	checksBody   string
}

func newAllocationChecksBackend(t *testing.T, fixture allocationChecksFixture, checkReads *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every read, including the client-forwarded checks read, must carry
		// the browser's token, namespace and region.
		assertScopedBrowserRequest(t, r)
		switch r.URL.Path {
		case "/v1/allocation/alloc-1":
			writeJSON(t, w, json.RawMessage(fmt.Sprintf(`{
				"ID":"alloc-1","Namespace":"team-a","JobID":"example","TaskGroup":"web","ClientStatus":%q,
				"AllocatedResources":{"Shared":{"Ports":[{"Label":"http","Value":28080,"HostIP":"10.0.0.2"}]},
					"Tasks":{"app":{"Cpu":{"CpuShares":50},"Memory":{"MemoryMB":32}}}},
				"TaskStates":{"app":{"State":"running"}},
				"Job":%s
			}`, fixture.clientStatus, fixture.job)))
		case "/v1/allocation/alloc-1/services":
			writeJSON(t, w, json.RawMessage(`[{"ServiceName":"web","Address":"10.0.0.2","Port":28080}]`))
		case "/v1/client/allocation/alloc-1/stats":
			writeJSON(t, w, json.RawMessage(`{"ResourceUsage":{"CpuStats":{"Percent":1}},"Timestamp":1000000000}`))
		case "/v1/client/allocation/alloc-1/checks":
			*checkReads++
			if fixture.checksStatus != 0 && fixture.checksStatus != http.StatusOK {
				http.Error(w, "checks read refused", fixture.checksStatus)
				return
			}
			writeJSON(t, w, json.RawMessage(fixture.checksBody))
		default:
			http.NotFound(w, r)
		}
	}))
}

func newAllocationChecksHandler(t *testing.T, fixture allocationChecksFixture) (*AllocationsHandler, *int) {
	t.Helper()
	checkReads := new(int)
	backend := newAllocationChecksBackend(t, fixture, checkReads)
	t.Cleanup(backend.Close)
	return NewAllocationsHandler(newJobsTestHandler(t, backend.URL)), checkReads
}

func getAllocationChecksDetail(t *testing.T, fixture allocationChecksFixture) (allocationspartials.AllocationDetail, int) {
	t.Helper()
	handler, checkReads := newAllocationChecksHandler(t, fixture)
	request := requestWithToken(http.MethodGet, "/ui/allocations/alloc-1?namespace=team-a&region=west")
	detail, err := handler.getAllocationDetail(request, "alloc-1", GetTokenFromRequest(request), true)
	if err != nil {
		t.Fatalf("get allocation detail: %v", err)
	}
	return detail, *checkReads
}

// serveAllocationChecksHTMX makes an htmx request for target and returns the
// body and the number of checks reads it caused.
func serveAllocationChecksHTMX(t *testing.T, fixture allocationChecksFixture, target string) (string, int) {
	t.Helper()
	handler, checkReads := newAllocationChecksHandler(t, fixture)
	request := requestWithToken(http.MethodGet, target)
	request.Header.Set(HXRequest, "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("%s status = %d, body: %s", target, response.Code, response.Body.String())
	}
	return response.Body.String(), *checkReads
}

func TestAllocationDetailServiceCheckStates(t *testing.T) {
	cases := []struct {
		name           string
		fixture        allocationChecksFixture
		wantState      string
		wantCheckReads int
		wantGroups     int
		wantConsul     []string
	}{
		{
			name:           "checks available",
			fixture:        allocationChecksFixture{clientStatus: "running", job: allocationChecksJobWithServices, checksBody: allocationChecksResults},
			wantState:      allocationspartials.CheckStateReady,
			wantCheckReads: 1,
			wantGroups:     2,
			wantConsul:     []string{"admin", "legacy"},
		},
		{
			name:           "checks declared but none reported yet",
			fixture:        allocationChecksFixture{clientStatus: "running", job: allocationChecksJobWithServices, checksBody: `{}`},
			wantState:      allocationspartials.CheckStateReady,
			wantCheckReads: 1,
			wantConsul:     []string{"admin", "legacy"},
		},
		{
			name:      "allocation has no checks",
			fixture:   allocationChecksFixture{clientStatus: "running", job: `{"TaskGroups":[{"Name":"web","Tasks":[{"Name":"app"}]}]}`},
			wantState: allocationspartials.CheckStateNone,
		},
		{
			name: "only consul-provider checks",
			fixture: allocationChecksFixture{clientStatus: "running", job: `{"TaskGroups":[{"Name":"web",
				"Services":[{"Name":"legacy","Provider":"consul","Checks":[{"Name":"tcp","Type":"tcp"}]}]}]}`},
			wantState:  allocationspartials.CheckStateNone,
			wantConsul: []string{"legacy"},
		},
		{
			name:           "checks read denied",
			fixture:        allocationChecksFixture{clientStatus: "running", job: allocationChecksJobWithServices, checksStatus: http.StatusForbidden},
			wantState:      allocationspartials.CheckStateDenied,
			wantCheckReads: 1,
			wantConsul:     []string{"admin", "legacy"},
		},
		{
			name:           "checks read failed",
			fixture:        allocationChecksFixture{clientStatus: "running", job: allocationChecksJobWithServices, checksStatus: http.StatusInternalServerError},
			wantState:      allocationspartials.CheckStateUnavailable,
			wantCheckReads: 1,
			wantConsul:     []string{"admin", "legacy"},
		},
		{
			name:       "allocation not running",
			fixture:    allocationChecksFixture{clientStatus: "complete", job: allocationChecksJobWithServices, checksBody: allocationChecksResults},
			wantState:  allocationspartials.CheckStateNotRunning,
			wantConsul: []string{"admin", "legacy"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			detail, checkReads := getAllocationChecksDetail(t, tc.fixture)
			if detail.ChecksState != tc.wantState {
				t.Fatalf("checks state = %q, want %q", detail.ChecksState, tc.wantState)
			}
			if checkReads != tc.wantCheckReads {
				t.Fatalf("checks reads = %d, want %d", checkReads, tc.wantCheckReads)
			}
			if len(detail.ServiceChecks) != tc.wantGroups {
				t.Fatalf("service check groups = %d, want %d: %#v", len(detail.ServiceChecks), tc.wantGroups, detail.ServiceChecks)
			}
			if strings.Join(detail.ConsulCheckedServices, ",") != strings.Join(tc.wantConsul, ",") {
				t.Fatalf("consul services = %v, want %v", detail.ConsulCheckedServices, tc.wantConsul)
			}
			// A failed checks read must not take the rest of the page with it.
			if !detail.ServicesReady || len(detail.Services) != 1 || len(detail.Ports) != 1 || len(detail.Tasks) != 1 || !detail.StatsReady {
				t.Fatalf("checks state hid other allocation data: %#v", detail)
			}
		})
	}
}

func TestAllocationDetailProjectsServiceChecksGroupedByService(t *testing.T) {
	detail, _ := getAllocationChecksDetail(t, allocationChecksFixture{
		clientStatus: "running", job: allocationChecksJobWithServices, checksBody: allocationChecksResults,
	})
	if len(detail.ServiceChecks) != 2 {
		t.Fatalf("service check groups = %#v", detail.ServiceChecks)
	}
	api, web := detail.ServiceChecks[0], detail.ServiceChecks[1]
	if api.Service != "api" || api.Task != "app" || len(api.Checks) != 1 {
		t.Fatalf("task-level service checks were not grouped: %#v", api)
	}
	ready := api.Checks[0]
	if ready.Name != "ready" || ready.Status != "success" || ready.Mode != "readiness" || ready.Output != "ok" || !ready.Timestamp.Equal(time.Unix(1700000005, 0)) {
		t.Fatalf("readiness check was not projected: %#v", ready)
	}
	if web.Service != "web" || web.Task != "" || len(web.Checks) != 2 {
		t.Fatalf("group-level service checks were not grouped: %#v", web)
	}
	if web.Checks[0].Name != "alive" || web.Checks[1].Name != "alive-tcp" {
		t.Fatalf("checks are not ordered by name: %#v", web.Checks)
	}
	if web.Checks[0].StatusCode != 500 || web.Checks[0].Status != "failure" {
		t.Fatalf("failing check was not projected: %#v", web.Checks[0])
	}
	if !web.Checks[1].Timestamp.IsZero() || web.Checks[1].Status != "pending" {
		t.Fatalf("an unrun check must not carry a fabricated timestamp: %#v", web.Checks[1])
	}
}

func TestAllocationDetailPageRendersWhenChecksReadFails(t *testing.T) {
	body, checkReads := serveAllocationChecksHTMX(t, allocationChecksFixture{
		clientStatus: "running", job: allocationChecksJobWithServices, checksStatus: http.StatusServiceUnavailable,
	}, "/ui/allocations/alloc-1/tasks?namespace=team-a&region=west")
	assertContainsAll(t, body,
		"Service Health Checks", "Health check results are unavailable",
		"Live Services", "Network Ports", "Tasks (1)",
	)
	if checkReads != 1 {
		t.Fatalf("checks reads = %d, want 1", checkReads)
	}
}

func TestAllocationLiveStatisticsPollDoesNotReadChecks(t *testing.T) {
	_, checkReads := serveAllocationChecksHTMX(t, allocationChecksFixture{
		clientStatus: "running", job: allocationChecksJobWithServices, checksBody: allocationChecksResults,
	}, "/ui/allocations/alloc-1/stats?namespace=team-a&region=west")
	if checkReads != 0 {
		t.Fatalf("statistics poll read checks %d times", checkReads)
	}
}

func renderAllocationServiceChecks(t *testing.T, detail allocationspartials.AllocationDetail) string {
	t.Helper()
	var output strings.Builder
	if err := allocationspartials.ServiceChecksSection(detail).Render(context.Background(), &output); err != nil {
		t.Fatalf("render service checks: %v", err)
	}
	return output.String()
}

func TestServiceChecksSectionRendering(t *testing.T) {
	checked := time.Date(2026, 3, 4, 5, 6, 7, 0, time.Local)
	ready := allocationspartials.AllocationDetail{
		Status:      "running",
		ChecksState: allocationspartials.CheckStateReady,
		ServiceChecks: []allocationspartials.AllocationServiceChecks{
			{Service: "api", Task: "app", Checks: []allocationspartials.AllocationCheck{
				{Name: "ready", Mode: "readiness", Status: "success", Output: "ok", Timestamp: checked},
			}},
			{Service: "web", Checks: []allocationspartials.AllocationCheck{
				{Name: "alive", Mode: "healthiness", Status: "failure", StatusCode: 500, Output: `<script>alert(1)</script> refused`, Timestamp: checked},
				{Name: "alive-tcp", Mode: "healthiness", Status: "pending"},
				{Name: "odd", Mode: "healthiness", Status: "mystery", Timestamp: checked},
			}},
		},
		ConsulCheckedServices: []string{"legacy"},
	}
	cases := []struct {
		name    string
		detail  allocationspartials.AllocationDetail
		want    []string
		notWant []string
	}{
		{
			name:   "checks available",
			detail: ready,
			want: []string{
				`data-testid="allocation-service-checks"`, "Service Health Checks",
				`data-service-checks="api"`, "task app", `data-service-checks="web"`,
				`data-check-status="success"`, "Healthy", "readiness",
				`data-check-status="failure"`, "Unhealthy", "HTTP 500",
				`data-check-status="pending"`, "Pending", "Not yet run",
				`data-check-status="mystery"`, "mystery",
				"&lt;script&gt;alert(1)&lt;/script&gt; refused",
				checked.Format("Jan 2, 15:04:05"),
				"legacy", "Health for these services is reported by Consul",
			},
			notWant: []string{"<script>alert(1)</script>"},
		},
		{
			name:   "checks declared but none reported",
			detail: allocationspartials.AllocationDetail{Status: "running", ChecksState: allocationspartials.CheckStateReady},
			want:   []string{"No check results have been reported yet."},
		},
		{
			name:    "no checks",
			detail:  allocationspartials.AllocationDetail{Status: "running", ChecksState: allocationspartials.CheckStateNone},
			want:    []string{"No service health checks are defined for this allocation."},
			notWant: []string{"reported by Consul"},
		},
		{
			name:    "zero value is treated as no checks",
			detail:  allocationspartials.AllocationDetail{},
			want:    []string{"No service health checks are defined for this allocation."},
			notWant: []string{"Healthy", "Unhealthy"},
		},
		{
			name:    "consul only",
			detail:  allocationspartials.AllocationDetail{Status: "running", ChecksState: allocationspartials.CheckStateNone, ConsulCheckedServices: []string{"legacy"}},
			want:    []string{"legacy", "Health for these services is reported by Consul"},
			notWant: []string{"No service health checks are defined", "Healthy"},
		},
		{
			name:    "denied",
			detail:  allocationspartials.AllocationDetail{Status: "running", ChecksState: allocationspartials.CheckStateDenied},
			want:    []string{"Health checks unavailable", "Your token does not allow reading health check results for this allocation."},
			notWant: []string{"Healthy", "Unhealthy"},
		},
		{
			name:    "unavailable",
			detail:  allocationspartials.AllocationDetail{Status: "running", ChecksState: allocationspartials.CheckStateUnavailable},
			want:    []string{"Health checks unavailable", "Health check results are unavailable. The client running this allocation may be unreachable."},
			notWant: []string{"Healthy", "Unhealthy"},
		},
		{
			name:    "not running",
			detail:  allocationspartials.AllocationDetail{Status: "complete", ChecksState: allocationspartials.CheckStateNotRunning},
			want:    []string{"Health unknown", "Health checks run only while the allocation is running."},
			notWant: []string{"Healthy", "Unhealthy"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			html := renderAllocationServiceChecks(t, tc.detail)
			assertContainsAll(t, html, tc.want...)
			for _, unwanted := range tc.notWant {
				if strings.Contains(html, unwanted) {
					t.Fatalf("rendered %q unexpectedly: %s", unwanted, html)
				}
			}
		})
	}
}

func TestAllocationTasksTabIncludesServiceChecks(t *testing.T) {
	html := renderAllocationTasks(t, allocationspartials.AllocationDetail{ServicesReady: true, StatsReady: true})
	assertContainsAll(t, html, `data-testid="allocation-service-checks"`, "Service Health Checks")
}
