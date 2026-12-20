package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

func TestAllocationRouteHandler(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/ui/allocations/a1", allocationRouteDetail},
		{"/ui/allocations/a1/logs", allocationRouteLogs},
		{"/ui/allocations/a1/logs/", allocationRouteLogs},
		{"/ui/allocations/a1/logs/stream", allocationRouteLogs},
		{"/ui/allocations/a1/web/logs", allocationRouteLogs},
		{"/ui/allocations/a1/logs/logs", allocationRouteLogs},
		{"/ui/allocations/a1/web", allocationRouteDetail},
		{"/ui/allocations/a1/logsvc", allocationRouteDetail},
		{"/ui/allocations/a1/web/fs/alloc/logs", allocationRouteDetail},
		{"/ui/allocations/a1/fs/alloc/logs", allocationRouteDetail},
		{"/ui/allocations/a1/web/fs", allocationRouteDetail},
		{"/ui/allocations/a1/exec/ws", allocationRouteExec},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			if got := allocationRouteHandler(tc.path); got != tc.want {
				t.Fatalf("allocationRouteHandler(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestParseAllocationLogsPath(t *testing.T) {
	cases := []struct {
		path       string
		wantAlloc  string
		wantTask   string
		wantStream bool
		wantOK     bool
	}{
		{path: "/ui/allocations/a1/logs", wantAlloc: "a1", wantOK: true},
		{path: "/ui/allocations/a1/logs/", wantAlloc: "a1", wantOK: true},
		{path: "/ui/allocations/a1/logs/stream", wantAlloc: "a1", wantStream: true, wantOK: true},
		{path: "/ui/allocations/a1/web/logs", wantAlloc: "a1", wantTask: "web", wantOK: true},
		{path: "/ui/allocations/a1/logs/logs", wantAlloc: "a1", wantTask: "logs", wantOK: true},
		{path: "/ui/allocations/a1/web/logs/stream", wantOK: false},
		{path: "/ui/allocations/a1/web/fs/alloc/logs", wantOK: false},
		{path: "/ui/allocations/a1", wantOK: false},
		{path: "/ui/allocations//logs", wantOK: false},
		{path: "/ui/jobs/a1/logs", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			got, ok := parseAllocationLogsPath(tc.path)
			if ok != tc.wantOK {
				t.Fatalf("ok = %t, want %t (%#v)", ok, tc.wantOK, got)
			}
			if !ok {
				return
			}
			if got.allocID != tc.wantAlloc || got.task != tc.wantTask || got.stream != tc.wantStream {
				t.Fatalf("parseAllocationLogsPath(%q) = %#v", tc.path, got)
			}
		})
	}
}

func TestAllocationTaskVolumeMounts(t *testing.T) {
	cases := []struct {
		name string
		task *api.Task
		want []allocationspartials.TaskVolumeMount
	}{
		{name: "nil task", task: nil, want: nil},
		{name: "no mounts", task: &api.Task{Name: "app"}, want: nil},
		{
			name: "mounts keep job order and default to writable",
			task: &api.Task{Name: "app", VolumeMounts: []*api.VolumeMount{
				{Volume: new("data"), Destination: new("/srv/data"), ReadOnly: new(true)},
				nil,
				{Volume: new("cache"), Destination: new("/var/cache")},
			}},
			want: []allocationspartials.TaskVolumeMount{
				{Volume: "data", Destination: "/srv/data", ReadOnly: true},
				{Volume: "cache", Destination: "/var/cache"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := allocationTaskVolumeMounts(tc.task)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("allocationTaskVolumeMounts() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

const allocationTasksJob = `{"TaskGroups":[{"Name":"web",
	"Volumes":{"data":{"Name":"data","Type":"host","Source":"data"}},
	"Tasks":[
		{"Name":"app","VolumeMounts":[
			{"Volume":"data","Destination":"/srv/<b>data</b>","ReadOnly":true},
			{"Volume":"scratch","Destination":"/tmp/scratch","ReadOnly":false}
		]},
		{"Name":"sidecar"}
	]}]}`

// newAllocationBackend serves one allocation, given as JSON, and fails the
// test if any read lacks the browser's scope.
func newAllocationBackend(t *testing.T, allocID, allocJSON string) *Handler {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertScopedBrowserRequest(t, r)
		if r.URL.Path != "/v1/allocation/"+allocID {
			http.NotFound(w, r)
			return
		}
		writeJSON(t, w, json.RawMessage(allocJSON))
	}))
	t.Cleanup(backend.Close)
	return newJobsTestHandler(t, backend.URL)
}

// newAllocationTasksBackend serves an allocation with two tasks, one of which
// mounts volumes.
func newAllocationTasksBackend(t *testing.T) *Handler {
	t.Helper()
	return newAllocationBackend(t, "alloc-1", `{
		"ID":"alloc-1","Namespace":"team-a","JobID":"example","TaskGroup":"web","ClientStatus":"running",
		"TaskStates":{"app":{"State":"running"},"sidecar":{"State":"running"}},
		"Job":`+allocationTasksJob+`
	}`)
}

// serveAllocationTaskRequest makes a request carrying the browser's token.
func serveAllocationTaskRequest(t *testing.T, handler http.Handler, target string, htmx bool, wantStatus int) string {
	t.Helper()
	request := requestWithToken(http.MethodGet, target)
	if htmx {
		request.Header.Set(HXRequest, "true")
	}
	return serveRequest(t, handler, request, wantStatus)
}

func TestAllocationTaskDetailRoute(t *testing.T) {
	cases := []struct {
		name       string
		target     string
		htmx       bool
		wantStatus int
		want       []string
		absent     []string
	}{
		{
			name:       "task URL serves the allocation page scoped to the task",
			target:     "/ui/allocations/alloc-1/app?namespace=team-a&region=west",
			wantStatus: http.StatusOK,
			want: []string{
				`data-allocation-task-view="app"`,
				`data-task-volume-mounts="app"`,
				"/srv/&lt;b&gt;data&lt;/b&gt;",
				"scratch",
				"Read only",
				"/ui/allocations/alloc-1/app/logs",
			},
			absent: []string{`data-task-card="sidecar"`, "/srv/<b>data</b>"},
		},
		{
			name:       "task URL with a trailing slash",
			target:     "/ui/allocations/alloc-1/sidecar/?namespace=team-a&region=west",
			wantStatus: http.StatusOK,
			want:       []string{`data-allocation-task-view="sidecar"`, `data-task-card="sidecar"`},
			absent:     []string{`data-task-card="app"`, `data-task-volume-mounts="sidecar"`},
		},
		{
			name:       "task URL over htmx",
			target:     "/ui/allocations/alloc-1/app?namespace=team-a&region=west",
			htmx:       true,
			wantStatus: http.StatusOK,
			want:       []string{`data-allocation-task-view="app"`, `data-task-volume-mounts="app"`},
			absent:     []string{`data-task-card="sidecar"`},
		},
		{
			name:       "unknown task is not found",
			target:     "/ui/allocations/alloc-1/missing?namespace=team-a&region=west",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "tasks tab still lists every task with its mounts",
			target:     "/ui/allocations/alloc-1/tasks?namespace=team-a&region=west",
			htmx:       true,
			wantStatus: http.StatusOK,
			want:       []string{`data-task-card="app"`, `data-task-card="sidecar"`, `data-task-volume-mounts="app"`},
			absent:     []string{"data-allocation-task-view"},
		},
		{
			name:       "allocation page lists every task",
			target:     "/ui/allocations/alloc-1?namespace=team-a&region=west",
			wantStatus: http.StatusOK,
			want:       []string{`data-task-card="app"`, `data-task-card="sidecar"`},
			absent:     []string{"data-allocation-task-view"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := serveAllocationTaskRequest(t, NewAllocationsHandler(newAllocationTasksBackend(t)), tc.target, tc.htmx, tc.wantStatus)
			assertContainsAll(t, body, tc.want...)
			for _, value := range tc.absent {
				if strings.Contains(body, value) {
					t.Errorf("response contains %q", value)
				}
			}
		})
	}
}

func TestAllocationLogsTaskFromPath(t *testing.T) {
	cases := []struct {
		name       string
		target     string
		wantStatus int
		wantTask   string
	}{
		{name: "path names the task", target: "/ui/allocations/alloc-1/sidecar/logs?namespace=team-a&region=west", wantStatus: http.StatusOK, wantTask: "sidecar"},
		{name: "path wins over the query", target: "/ui/allocations/alloc-1/sidecar/logs?task=app&namespace=team-a&region=west", wantStatus: http.StatusOK, wantTask: "sidecar"},
		{name: "query still selects on the tab URL", target: "/ui/allocations/alloc-1/logs?task=sidecar&namespace=team-a&region=west", wantStatus: http.StatusOK, wantTask: "sidecar"},
		{name: "first task by default", target: "/ui/allocations/alloc-1/logs?namespace=team-a&region=west", wantStatus: http.StatusOK, wantTask: "app"},
		{name: "unknown task in the path is not found", target: "/ui/allocations/alloc-1/missing/logs?namespace=team-a&region=west", wantStatus: http.StatusNotFound},
		{name: "extra segments are not found", target: "/ui/allocations/alloc-1/app/logs/extra?namespace=team-a&region=west", wantStatus: http.StatusNotFound},
	}
	for _, tc := range cases {
		for _, htmx := range []bool{false, true} {
			name := tc.name + "/full page"
			if htmx {
				name = tc.name + "/htmx"
			}
			t.Run(name, func(t *testing.T) {
				body := serveAllocationTaskRequest(t, NewAllocationLogsHandler(newAllocationTasksBackend(t)), tc.target, htmx, tc.wantStatus)
				if tc.wantTask == "" {
					return
				}
				// The viewer arguments are JSON strings inside an HTML attribute.
				assertContainsAll(t, body, `logViewer(&#34;alloc-1&#34;, &#34;`+tc.wantTask+`&#34;`)
			})
		}
	}
}

// The allocation sits in the middle group so that neither a first-match nor a
// last-wins lookup lands on it by accident.
const allocationGroupsJob = `{"TaskGroups":[
	{"Name":"a","Tasks":[{"Name":"app","VolumeMounts":[{"Volume":"vol-alpha","Destination":"/srv/alpha-only"}]}]},
	{"Name":"b","Tasks":[{"Name":"app","VolumeMounts":[{"Volume":"vol-bravo","Destination":"/srv/bravo-only"}]}]},
	{"Name":"c","Tasks":[{"Name":"app","VolumeMounts":[{"Volume":"vol-charlie","Destination":"/srv/charlie-only"}]}]}
]}`

func TestAllocationTaskViewUsesOwnGroup(t *testing.T) {
	for _, htmx := range []bool{false, true} {
		name := "full page"
		if htmx {
			name = "htmx"
		}
		t.Run(name, func(t *testing.T) {
			handler := newAllocationBackend(t, "alloc-b", `{
				"ID":"alloc-b","Namespace":"team-a","JobID":"example","TaskGroup":"b","ClientStatus":"running",
				"TaskStates":{"app":{"State":"running"}},
				"Job":`+allocationGroupsJob+`
			}`)
			body := serveAllocationTaskRequest(t, NewAllocationsHandler(handler), "/ui/allocations/alloc-b/app?namespace=team-a&region=west", htmx, http.StatusOK)
			assertContainsAll(t, body,
				`data-allocation-task-view="app"`,
				`data-task-volume-mounts="app"`,
				"vol-bravo",
				"/srv/bravo-only",
			)
			for _, value := range []string{"vol-alpha", "/srv/alpha-only", "vol-charlie", "/srv/charlie-only"} {
				if strings.Contains(body, value) {
					t.Errorf("response contains %q from another group", value)
				}
			}
		})
	}
}
