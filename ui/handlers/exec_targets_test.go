package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

func TestProjectExecTargets(t *testing.T) {
	running := &api.TaskState{State: "running"}
	dead := &api.TaskState{State: "dead"}
	allocations := []*api.AllocationListStub{
		nil,
		{ID: "alloc-b", Name: "example.web[1]", TaskGroup: "web", NodeName: "node-b", ClientStatus: "running",
			TaskStates: map[string]*api.TaskState{"app": running, "sidecar": running, "init": dead}},
		{ID: "alloc-a", Name: "example.web[0]", TaskGroup: "web", NodeName: "node-a", ClientStatus: "running",
			TaskStates: map[string]*api.TaskState{"app": running}},
		{ID: "alloc-done", Name: "example.web[2]", TaskGroup: "web", ClientStatus: "complete",
			TaskStates: map[string]*api.TaskState{"app": running}},
		{ID: "alloc-pending", Name: "example.web[3]", TaskGroup: "web", ClientStatus: "pending",
			TaskStates: map[string]*api.TaskState{"app": running}},
		{ID: "alloc-api", Name: "example.api[0]", TaskGroup: "api", NodeName: "node-c", ClientStatus: "running",
			TaskStates: map[string]*api.TaskState{"server": running, "nil-state": nil}},
	}

	tests := []struct {
		name  string
		group string
		want  []string
	}{
		{
			name:  "whole job lists running tasks of running allocations by group, task and allocation",
			group: "",
			want:  []string{"api/server/alloc-api", "web/app/alloc-a", "web/app/alloc-b", "web/sidecar/alloc-b"},
		},
		{
			name:  "task group keeps only its own allocations",
			group: "web",
			want:  []string{"web/app/alloc-a", "web/app/alloc-b", "web/sidecar/alloc-b"},
		},
		{
			name:  "unknown task group has no targets",
			group: "missing",
			want:  nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			targets := projectExecTargets(allocations, test.group, "team-a", "west")
			got := make([]string, 0, len(targets))
			for _, target := range targets {
				got = append(got, target.TaskGroup+"/"+target.Task+"/"+target.AllocID)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("targets = %v, want %v", got, test.want)
			}
		})
	}
}

func TestProjectExecTargetsBuildsScopedExecURL(t *testing.T) {
	targets := projectExecTargets([]*api.AllocationListStub{{
		ID: "alloc/one", Name: "example.web[0]", TaskGroup: "web", NodeName: "node-a", ClientStatus: "running",
		TaskStates: map[string]*api.TaskState{"app&x=1": {State: "running"}},
	}}, "", "team a", "west")
	if len(targets) != 1 {
		t.Fatalf("targets = %#v, want one", targets)
	}
	target := targets[0]
	parsed, err := url.Parse(target.URL)
	if err != nil {
		t.Fatalf("parse exec URL %q: %v", target.URL, err)
	}
	if parsed.EscapedPath() != "/ui/allocations/alloc%2Fone/exec" {
		t.Fatalf("exec path = %q", parsed.EscapedPath())
	}
	query := parsed.Query()
	if query.Get("task") != "app&x=1" || query.Get("namespace") != "team a" || query.Get("region") != "west" || query.Has("x") {
		t.Fatalf("exec query = %v", query)
	}
	if target.AllocShortID != "alloc/on" || target.AllocName != "example.web[0]" || target.NodeName != "node-a" {
		t.Fatalf("target = %#v", target)
	}
}

func TestJobOverviewExecTargets(t *testing.T) {
	management := aclTokenPermissions("management")
	noExec := aclTokenPermissions("client")

	tests := []struct {
		name        string
		jobType     string
		allocations string
		permissions *UserPermissions
		wantTargets int
	}{
		{name: "service job with a running allocation and no ACL context", jobType: "service", allocations: runningExecAllocations, wantTargets: 2},
		{name: "system job with a management token", jobType: "system", allocations: runningExecAllocations, permissions: management, wantTargets: 2},
		{name: "token without alloc-exec hides the action", jobType: "service", allocations: runningExecAllocations, permissions: noExec, wantTargets: 0},
		{name: "no running allocation hides the action", jobType: "service", allocations: stoppedExecAllocations, wantTargets: 0},
		{name: "batch job has no job-level exec", jobType: "batch", allocations: runningExecAllocations, wantTargets: 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assertRequestHeaderValue(t, r, "X-Nomad-Token", "browser-token")
				switch r.URL.Path {
				case "/v1/job/example":
					writeJSON(t, w, json.RawMessage(`{"ID":"example","Name":"example","Type":"`+test.jobType+`","Status":"running","TaskGroups":[{"Name":"web","Tasks":[{"Name":"app"},{"Name":"sidecar"}]}]}`))
				case "/v1/job/example/allocations":
					writeJSON(t, w, json.RawMessage(test.allocations))
				default:
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()

			handler := NewJobsHandler(newJobsTestHandler(t, backend.URL))
			request := requestWithToken(http.MethodGet, "/ui/jobs/example@team-a")
			if test.permissions != nil {
				request = request.WithContext(WithPermissions(request.Context(), test.permissions))
			}
			detail, err := handler.getJobOverview(request, "example", "team-a", "browser-token")
			if err != nil || detail == nil {
				t.Fatalf("get job overview: %v", err)
			}
			if len(detail.ExecTargets) != test.wantTargets {
				t.Fatalf("exec targets = %#v, want %d", detail.ExecTargets, test.wantTargets)
			}
			assertExecTargetsScoped(t, detail.ExecTargets, "team-a")
		})
	}
}

func TestTaskGroupExecTargets(t *testing.T) {
	noExec := aclTokenPermissions("client")

	tests := []struct {
		name        string
		query       string
		permissions *UserPermissions
		want        []string
	}{
		{name: "running allocations of the group only", want: []string{"alloc-alpha", "alloc-zeta"}},
		{name: "allocation status filter does not narrow exec choices", query: "&status=complete", want: []string{"alloc-alpha", "alloc-zeta"}},
		{name: "token without alloc-exec hides the action", permissions: noExec, want: nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := newTaskGroupRuntimeBackend(t, false)
			defer backend.Close()
			handler := NewJobsHandler(newJobsTestHandler(t, backend.URL))
			request := requestWithToken(http.MethodGet, "/ui/jobs/example@team-a/taskgroups/web?namespace=team-a&region=west"+test.query)
			if test.permissions != nil {
				request = request.WithContext(WithPermissions(request.Context(), test.permissions))
			}
			detail, err := handler.getLiveTaskGroupDetail(request, "example@team-a", "web")
			if err != nil {
				t.Fatalf("get task group detail: %v", err)
			}
			got := make([]string, 0, len(detail.ExecTargets))
			for _, target := range detail.ExecTargets {
				if target.TaskGroup != "web" || target.Task != "app" {
					t.Fatalf("unexpected target %#v", target)
				}
				got = append(got, target.AllocID)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("exec allocations = %v, want %v", got, test.want)
			}
			assertExecTargetsScoped(t, detail.ExecTargets, "team-a")
		})
	}
}

// aclTokenPermissions builds permissions for an ACL-enabled token with no
// policies attached, so only a management token holds alloc-exec.
func aclTokenPermissions(tokenType string) *UserPermissions {
	return NewUserPermissions(&ACLTokenInfo{Token: &api.ACLToken{Type: tokenType}, IsValid: true, ACLEnabled: true})
}

func assertExecTargetsScoped(t *testing.T, targets []allocationspartials.ExecTarget, namespace string) {
	t.Helper()
	for _, target := range targets {
		parsed, err := url.Parse(target.URL)
		if err != nil {
			t.Fatalf("parse exec URL %q: %v", target.URL, err)
		}
		if parsed.Query().Get("namespace") != namespace || parsed.Query().Get("task") != target.Task {
			t.Fatalf("exec URL %q lost its scope", target.URL)
		}
	}
}

const runningExecAllocations = `[
	{"ID":"alloc-running","Name":"example.web[0]","TaskGroup":"web","NodeName":"node-a","ClientStatus":"running","CreateTime":200,
	 "TaskStates":{"app":{"State":"running"},"sidecar":{"State":"running"}}},
	{"ID":"alloc-old","Name":"example.web[0]","TaskGroup":"web","NodeName":"node-b","ClientStatus":"complete","CreateTime":100,
	 "TaskStates":{"app":{"State":"dead"},"sidecar":{"State":"dead"}}}
]`

const stoppedExecAllocations = `[
	{"ID":"alloc-old","Name":"example.web[0]","TaskGroup":"web","NodeName":"node-b","ClientStatus":"complete","CreateTime":100,
	 "TaskStates":{"app":{"State":"dead"}}}
]`
