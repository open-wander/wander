package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/partials/taskgrouppartials"
)

func ptr[T any](v T) *T { return &v }

func TestProjectUpdateStrategy(t *testing.T) {
	tests := []struct {
		name string
		in   *api.UpdateStrategy
		want components.UpdateStrategyView
	}{
		{name: "nil is not set", in: nil, want: components.UpdateStrategyView{}},
		{
			name: "all fields",
			in: &api.UpdateStrategy{
				MaxParallel: ptr(2), HealthCheck: ptr("checks"), MinHealthyTime: ptr(10 * time.Second),
				HealthyDeadline: ptr(5 * time.Minute), ProgressDeadline: ptr(10 * time.Minute),
				Canary: ptr(1), AutoRevert: ptr(true), AutoPromote: ptr(true),
			},
			want: components.UpdateStrategyView{
				Set: true, MaxParallel: 2, HealthCheck: "checks", MinHealthyTime: "10s",
				HealthyDeadline: "5m0s", ProgressDeadline: "10m0s", Canary: 1, AutoRevert: true, AutoPromote: true,
			},
		},
		{
			name: "max parallel zero disables updates",
			in:   &api.UpdateStrategy{MaxParallel: ptr(0)},
			want: components.UpdateStrategyView{Set: true, Disabled: true},
		},
		{
			name: "partially nil",
			in:   &api.UpdateStrategy{MaxParallel: ptr(1), MinHealthyTime: ptr(30 * time.Second)},
			want: components.UpdateStrategyView{Set: true, MaxParallel: 1, MinHealthyTime: "30s"},
		},
		{name: "empty block has no max parallel so is not disabled", in: &api.UpdateStrategy{}, want: components.UpdateStrategyView{Set: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := projectUpdateStrategy(test.in); got != test.want {
				t.Fatalf("got %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestDeploymentDetailRendersHealthEvents(t *testing.T) {
	base := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		allocations  any
		allocStatus  int
		wantContains []string
		wantAbsent   []string
		wantOrder    []string
	}{
		{
			name: "newest first with nil health omitted and escaped names",
			allocations: []*api.AllocationListStub{
				{ID: "alloc-old", Name: "example.web[0]", TaskGroup: "web", DeploymentStatus: &api.AllocDeploymentStatus{Healthy: ptr(true), Timestamp: base}},
				{ID: "alloc-new", Name: "example.web[<b>1]", TaskGroup: "web", DeploymentStatus: &api.AllocDeploymentStatus{Healthy: ptr(false), Canary: true, Timestamp: base.Add(time.Minute)}},
				{ID: "alloc-pending", Name: "example.web[2]", TaskGroup: "web", DeploymentStatus: &api.AllocDeploymentStatus{}},
				{ID: "alloc-none", Name: "example.web[3]", TaskGroup: "web"},
			},
			wantContains: []string{"Allocation Health", "Unhealthy", "Healthy", "Canary", "example.web[&lt;b&gt;1]", "/ui/allocations/alloc-new?namespace=default"},
			wantAbsent:   []string{"alloc-pending", "alloc-none", "<b>1"},
			wantOrder:    []string{"alloc-new", "alloc-old"},
		},
		{
			name:         "empty state",
			allocations:  []*api.AllocationListStub{},
			wantContains: []string{"No allocation health events"},
		},
		{
			name:         "api failure degrades the section only",
			allocStatus:  http.StatusInternalServerError,
			wantContains: []string{"Allocation health events are unavailable", "Deployment"},
			wantAbsent:   []string{"No allocation health events"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := stateTestHandler(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/deployment/deployment-1":
					writeJSON(t, w, &api.Deployment{ID: "deployment-1", JobID: "example", Namespace: "default", Status: "running"})
				case "/v1/deployment/allocations/deployment-1":
					if test.allocStatus != 0 {
						http.Error(w, "boom", test.allocStatus)
						return
					}
					writeJSON(t, w, test.allocations)
				default:
					http.NotFound(w, r)
				}
			})
			body := serveStateRequest(t, handler, "/ui/deployments/deployment-1", http.StatusOK)
			assertContainsAll(t, body, test.wantContains...)
			for _, absent := range test.wantAbsent {
				if strings.Contains(body, absent) {
					t.Errorf("body contains %q", absent)
				}
			}
			if len(test.wantOrder) == 2 {
				assertOrderedHTML(t, body, test.wantOrder[0], test.wantOrder[1])
			}
		})
	}
}

func TestJobPageShowsUpdateStrategyAndActiveDeploymentLink(t *testing.T) {
	const jobJSON = `{"ID":"example","Name":"Example","Status":"running","Type":"service","TaskGroups":[
		{"Name":"web","Count":1,"Update":{"MaxParallel":2,"HealthCheck":"checks","MinHealthyTime":10000000000,"HealthyDeadline":300000000000,"ProgressDeadline":600000000000,"Canary":1,"AutoRevert":true,"AutoPromote":false}},
		{"Name":"worker","Count":1},
		{"Name":"frozen","Count":1,"Update":{"MaxParallel":0}}]}`
	tests := []struct {
		name       string
		deployment string
		status     int
		query      string
		wantLink   string
	}{
		{name: "running", deployment: `{"ID":"dep/1","Status":"running"}`, wantLink: "/ui/deployments/dep%2F1?namespace=default&amp;region=global"},
		{name: "paused", deployment: `{"ID":"dep/1","Status":"paused"}`, wantLink: "/ui/deployments/dep%2F1?namespace=default&amp;region=global"},
		{name: "pending", deployment: `{"ID":"dep/1","Status":"pending"}`, wantLink: "/ui/deployments/dep%2F1?namespace=default&amp;region=global"},
		{name: "blocked", deployment: `{"ID":"dep/1","Status":"blocked"}`, wantLink: "/ui/deployments/dep%2F1?namespace=default&amp;region=global"},
		{name: "unblocking", deployment: `{"ID":"dep/1","Status":"unblocking"}`, wantLink: "/ui/deployments/dep%2F1?namespace=default&amp;region=global"},
		{name: "initializing", deployment: `{"ID":"dep/1","Status":"initializing"}`, wantLink: "/ui/deployments/dep%2F1?namespace=default&amp;region=global"},
		{name: "scoped to namespace and region", deployment: `{"ID":"dep/1","Status":"running"}`, query: "?namespace=team-a&region=eu", wantLink: "/ui/deployments/dep%2F1?namespace=team-a&amp;region=eu"},
		{name: "failed", deployment: `{"ID":"dep/1","Status":"failed"}`},
		{name: "cancelled", deployment: `{"ID":"dep/1","Status":"cancelled"}`},
		{name: "successful", deployment: `{"ID":"dep/1","Status":"successful"}`},
		{name: "never deployed", deployment: `null`},
		{name: "api error", status: http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/acl/token/self":
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte("ACL support disabled"))
				case "/v1/job/example":
					writeJSON(t, w, json.RawMessage(jobJSON))
				case "/v1/job/example/deployment":
					if test.status != 0 {
						http.Error(w, "boom", test.status)
						return
					}
					writeJSON(t, w, json.RawMessage(test.deployment))
				case "/v1/job/example/summary", "/v1/job/example/allocations", "/v1/job/example/evaluations":
					writeJSON(t, w, json.RawMessage(`[]`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()
			t.Setenv("WANDER_ADDR", backend.URL)
			getTokenCache().Clear()
			router := NewRouter(newJobsTestHandler(t, backend.URL))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, requestWithToken(http.MethodGet, "/ui/jobs/example"+test.query))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if test.wantLink == "" {
				if strings.Contains(body, "/ui/deployments/") {
					t.Errorf("unexpected deployment link in body")
				}
			} else if !strings.Contains(body, `href="`+test.wantLink+`"`) {
				t.Errorf("deployment link %q not found", test.wantLink)
			}
			assertContainsAll(t, body, "Update Strategy", "5m0s", "10s", "checks", "Updates disabled", "Not set")
		})
	}
}

func TestTaskGroupDetailRendersUpdateStrategy(t *testing.T) {
	set := renderTaskGroupDetail(t, taskgroupWithUpdate(components.UpdateStrategyView{
		Set: true, MaxParallel: 3, HealthCheck: "task_states", MinHealthyTime: "10s", HealthyDeadline: "5m0s",
		ProgressDeadline: "10m0s", Canary: 2, AutoRevert: true,
	}))
	assertContainsAll(t, set, "Update Strategy", "task_states", "10s", "5m0s", "10m0s")
	if strings.Contains(set, "Not set") {
		t.Error("set strategy rendered as not set")
	}
	unset := renderTaskGroupDetail(t, taskgroupWithUpdate(components.UpdateStrategyView{}))
	assertContainsAll(t, unset, "Update Strategy", "Not set")
	disabled := renderTaskGroupDetail(t, taskgroupWithUpdate(components.UpdateStrategyView{Set: true, Disabled: true}))
	assertContainsAll(t, disabled, "Updates disabled")
}

func taskgroupWithUpdate(view components.UpdateStrategyView) taskgrouppartials.TaskGroupDetail {
	return taskgrouppartials.TaskGroupDetail{Name: "web", Count: 1, Update: view}
}
