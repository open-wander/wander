// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/a-h/templ"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
	"github.com/open-wander/wander/ui/templates/partials/csipartials"
	"github.com/open-wander/wander/ui/templates/partials/jobspartials"
	"github.com/open-wander/wander/ui/templates/partials/serverspartials"
)

// awkwardID would leave its route if it reached a URL without escaping.
const awkwardID = "x/../../allocations/a/files/download?path=p&z=#f"

func renderText(t *testing.T, component templ.Component) string {
	t.Helper()
	var out bytes.Buffer
	must.NoError(t, component.Render(context.Background(), &out))
	return html.UnescapeString(out.String())
}

func TestTemplatesEscapeIdentifiersInURLs(t *testing.T) {
	escaped := url.PathEscape(awkwardID)
	tests := []struct {
		name      string
		component templ.Component
		want      []string
	}{
		{
			name: "job allocations tab",
			component: jobspartials.AllocationsTabWithData(jobspartials.AllocationsTabData{
				JobID:      awkwardID,
				Pagination: jobspartials.JobAllocationsPagination{Page: 1, PerPage: 10, Total: 30, TotalPages: 3},
			}),
			want: []string{
				`hx-get="/ui/jobs/` + escaped + `/allocations/poll?page=1&per_page=10"`,
				`hx-get="/ui/jobs/` + escaped + `/allocations?page=2&per_page=10"`,
			},
		},
		{
			name: "version diff button",
			component: jobspartials.VersionsTab([]jobspartials.JobVersion{{
				Version: 2, Diff: &jobspartials.VersionDiff{OldVersion: 1},
			}}, awkwardID),
			want: []string{`hx-get="/ui/jobs/` + escaped + `/versions/2/diff/1"`},
		},
		{
			name: "volume row",
			component: csipartials.VolumesTable(csipartials.ListProps{
				Volumes: []csipartials.VolumeSummary{{ID: awkwardID, Name: "data"}},
			}),
			want: []string{
				`hx-get="/ui/csi/volumes/` + escaped + `"`,
				`href="/ui/csi/volumes/` + escaped + `"`,
			},
		},
		{
			name: "server row",
			component: serverspartials.ListContent(
				[]serverspartials.ServerSummary{{Name: awkwardID}},
				"name", "asc", serverspartials.PaginationMeta{Page: 1, PerPage: 10, Total: 1}, "/ui/servers"),
			want: []string{
				`hx-get="/ui/servers/` + escaped + `"`,
				`href="/ui/servers/` + escaped + `"`,
			},
		},
		{
			name: "files task selector",
			component: allocationspartials.FilesTabFull(allocationspartials.FilesTabProps{
				AllocID: awkwardID, Tasks: []string{"web", "db"}, SelectedTask: "web&path=/x",
			}),
			want: []string{`hx-get="/ui/allocations/` + escaped + `/files?task=web%26path%3D%2Fx"`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output := renderText(t, test.component)
			for _, want := range test.want {
				must.StrContains(t, output, want)
			}
		})
	}
}

// recordingCluster answers every read with an empty object and remembers the
// request targets, so a test can see exactly what the UI asked the agent for.
type recordingCluster struct {
	mu      sync.Mutex
	targets []string
}

func newRecordingCluster(t *testing.T, responses map[string]string) (*recordingCluster, *Handler) {
	t.Helper()
	cluster := &recordingCluster{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cluster.mu.Lock()
		cluster.targets = append(cluster.targets, r.URL.RequestURI())
		cluster.mu.Unlock()
		if response, ok := responses[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, response)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(backend.Close)
	return cluster, newJobsTestHandler(t, backend.URL)
}

func (c *recordingCluster) requested(prefix string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var matched []string
	for _, target := range c.targets {
		if strings.HasPrefix(target, prefix) {
			matched = append(matched, target)
		}
	}
	return matched
}

func TestInternalAPIPathsKeepIdentifiersInOneSegment(t *testing.T) {
	tests := []struct {
		name   string
		method string // GET unless set
		serve  func(*Handler) http.Handler
		// management signs the request in with a management token.
		management bool
		target     string
		prefix     string
		wantAPI    string // empty means the API must not be asked at all
	}{
		{name: "plugin with query characters", serve: func(h *Handler) http.Handler { return NewCSIHandler(h) },
			target: "/ui/csi/plugins/p%3Findex=9", prefix: "/v1/plugin/", wantAPI: "/v1/plugin/csi/p%3Findex=9"},
		{name: "plugin decoded once", serve: func(h *Handler) http.Handler { return NewCSIHandler(h) },
			target: "/ui/csi/plugins/a%2541", prefix: "/v1/plugin/", wantAPI: "/v1/plugin/csi/a%2541"},
		{name: "plugin twice encoded traversal", serve: func(h *Handler) http.Handler { return NewCSIHandler(h) },
			target: "/ui/csi/plugins/..%252F..%252Fnamespaces", prefix: "/v1/", wantAPI: "/v1/plugin/csi/..%252F..%252Fnamespaces"},
		{name: "plugin dot segment", serve: func(h *Handler) http.Handler { return NewCSIHandler(h) },
			target: "/ui/csi/plugins/%2E%2E", prefix: "/v1/"},
		{name: "plugin with slash", serve: func(h *Handler) http.Handler { return NewCSIHandler(h) },
			target: "/ui/csi/plugins/a%2F..", prefix: "/v1/plugin/"},
		{name: "volume with query characters", serve: func(h *Handler) http.Handler { return NewCSIHandler(h) },
			target: "/ui/csi/volumes/x%3Findex=9", prefix: "/v1/volume/", wantAPI: "/v1/volume/csi/x%3Findex=9"},
		{name: "volume dot segment", serve: func(h *Handler) http.Handler { return NewCSIHandler(h) },
			target: "/ui/csi/volumes/%2E%2E", prefix: "/v1/volume/"},
		{name: "client traversal", serve: func(h *Handler) http.Handler { return NewClientsHandler(h) },
			target: "/ui/clients/..%2Fclient%2Fgc%3Fnode_id=n", prefix: "/v1/"},
		{name: "client stats traversal", serve: func(h *Handler) http.Handler { return NewClientsHandler(h) },
			target: "/ui/clients/..%2F..%2Fagent/stats", prefix: "/v1/"},
		{name: "client monitor query", serve: func(h *Handler) http.Handler { return NewClientsHandler(h) },
			target: "/ui/clients/n%3Findex=9/monitor", prefix: "/v1/node/"},
		{name: "policy traversal", serve: func(h *Handler) http.Handler { return NewPoliciesHandler(h) },
			target: "/ui/access-control/policies/..%2F..%2Fclient%2Fgc", prefix: "/v1/"},
		{name: "variable query", serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewVariablesHandler(h).Detail) },
			target: "/ui/variables/nomad%2Fjobs%2Fa%3Findex=9", prefix: "/v1/var/"},
		{name: "variable traversal", serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewVariablesHandler(h).Detail) },
			target: "/ui/variables/..%2Fagent%2Fself", prefix: "/v1/var/"},
		{name: "ordinary variable", serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewVariablesHandler(h).Detail) },
			target: "/ui/variables/nomad%2Fjobs%2Fa", prefix: "/v1/var/", wantAPI: "/v1/var/nomad/jobs/a"},
		{name: "allocation query", serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewAllocationsHandler(h).Detail) },
			target: "/ui/allocations/a%3Findex=9", prefix: "/v1/"},
		{name: "allocation dot segment", serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewAllocationsHandler(h).Detail) },
			target: "/ui/allocations/%2E%2E/tasks", prefix: "/v1/"},
		{name: "allocation restart", method: http.MethodPost, serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewAllocationsHandler(h).Restart) },
			target: "/ui/allocations/a%3Fx=1/restart", prefix: "/v1/"},
		{name: "allocation stop", method: http.MethodPost, serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewAllocationsHandler(h).Stop) },
			target: "/ui/allocations/a%3Fx=1/stop", prefix: "/v1/"},
		{name: "ordinary allocation", serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewAllocationsHandler(h).Detail) },
			target: "/ui/allocations/8a7b0c9d-1111-2222-3333-444455556666", prefix: "/v1/allocation/", wantAPI: "/v1/allocation/8a7b0c9d-1111-2222-3333-444455556666"},
		{name: "allocation logs", serve: func(h *Handler) http.Handler { return NewAllocationLogsHandler(h) },
			target: "/ui/allocations/a%3Fx=1/logs", prefix: "/v1/"},
		{name: "allocation exec", serve: func(h *Handler) http.Handler { return NewExecHandler(h) },
			target: "/ui/allocations/a%3Fx=1/exec/ws?task=web", prefix: "/v1/"},
		{name: "deployment", serve: func(h *Handler) http.Handler { return NewDeploymentsHandler(h) },
			target: "/ui/deployments/d%253Findex=9", prefix: "/v1/"},
		{name: "deployment action", method: http.MethodPost, serve: func(h *Handler) http.Handler { return NewDeploymentsAPIHandler(h) },
			target: "/api/deployments/d%3Fx=1/fail", prefix: "/v1/"},
		{name: "ordinary deployment", serve: func(h *Handler) http.Handler { return NewDeploymentsHandler(h) },
			target: "/ui/deployments/deployment-1", prefix: "/v1/deployment/", wantAPI: "/v1/deployment/deployment-1"},
		{name: "evaluation", serve: func(h *Handler) http.Handler { return NewEvaluationsHandler(h) },
			target: "/ui/evaluations/e%253Findex=9", prefix: "/v1/"},
		{name: "ordinary evaluation", serve: func(h *Handler) http.Handler { return NewEvaluationsHandler(h) },
			target: "/ui/evaluations/evaluation-1", prefix: "/v1/evaluation/", wantAPI: "/v1/evaluation/evaluation-1"},
		{name: "token", management: true, serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewACLManagementHandler(h).ServeTokensHTTP) },
			target: aclTokensPath + "/t%3Fx=1", prefix: "/v1/"},
		{name: "role", management: true, serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewACLManagementHandler(h).ServeRolesHTTP) },
			target: aclRolesPath + "/%2E%2E", prefix: "/v1/"},
		{name: "ordinary role", management: true, serve: func(h *Handler) http.Handler { return http.HandlerFunc(NewACLManagementHandler(h).ServeRolesHTTP) },
			target: aclRolesPath + "/role-1", prefix: "/v1/acl/role/", wantAPI: "/v1/acl/role/role-1"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cluster, handler := newRecordingCluster(t, nil)
			response := httptest.NewRecorder()
			method := cmp.Or(test.method, http.MethodGet)
			request := httptest.NewRequest(method, test.target, nil)
			if test.management {
				request = managementRequest(method, test.target, nil)
			}
			test.serve(handler).ServeHTTP(response, request)

			requested := cluster.requested(test.prefix)
			if test.wantAPI == "" {
				must.SliceEmpty(t, requested)
				return
			}
			must.SliceNotEmpty(t, requested)
			path, _, _ := strings.Cut(requested[0], "?")
			must.Eq(t, test.wantAPI, path)
			must.StrNotContains(t, requested[0], "&index=")
			must.StrNotContains(t, requested[0], "?index=")
		})
	}
}

func TestVariableDeleteRefusesAPathThatIsNotOne(t *testing.T) {
	cluster, handler := newRecordingCluster(t, nil)
	response := httptest.NewRecorder()
	NewVariablesHandler(handler).Delete(response,
		httptest.NewRequest(http.MethodDelete, "/ui/variables/..%2Facl%2Fpolicy%2Fp?modify_index=1", nil))

	must.Eq(t, http.StatusBadRequest, response.Code)
	must.SliceEmpty(t, cluster.requested("/v1/"))
}

func TestJobNameContainingAtSign(t *testing.T) {
	tests := []struct {
		name          string
		target        string
		wantName      string
		wantNamespace string
	}{
		{name: "another namespace in the query keeps the whole name", target: "/?namespace=dev", wantName: "web@prod", wantNamespace: "dev"},
		{name: "baseline address without a namespace", target: "/", wantName: "web", wantNamespace: "prod"},
		{name: "query agrees with the suffix", target: "/?namespace=prod", wantName: "web", wantNamespace: "prod"},
		{name: "every namespace does not disagree", target: "/?namespace=*", wantName: "web", wantNamespace: "prod"},
		{name: "empty namespace does not disagree", target: "/?namespace=", wantName: "web", wantNamespace: "prod"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			name, namespace := splitJobReference(httptest.NewRequest(http.MethodGet, test.target, nil), "web@prod")
			must.Eq(t, test.wantName, name)
			must.Eq(t, test.wantNamespace, namespace)
		})
	}

	t.Run("suffix that cannot be a namespace", func(t *testing.T) {
		name, namespace := splitJobReference(httptest.NewRequest(http.MethodGet, "/", nil), "mail@example.com")
		must.Eq(t, "mail@example.com", name)
		must.Eq(t, "default", namespace)
	})
}

// The namespace switcher keeps the path, so a baseline address arrives with the
// newly chosen namespace beside the one in the path.
func TestBaselineJobPageAfterSwitchingNamespace(t *testing.T) {
	responses := map[string]string{
		"/v1/job/web":              `{"ID":"web","Name":"web","Namespace":"prod","TaskGroups":[{"Name":"api","Count":1}]}`,
		"/v1/job/mail@example.com": `{"ID":"mail@example.com","Name":"mail@example.com","Namespace":"dev"}`,
		"/v1/job/batch@nightly":    `{"ID":"batch@nightly","Name":"batch@nightly","Namespace":"dev"}`,
	}
	tests := []struct {
		name     string
		target   string
		code     int
		location string
		body     string
	}{
		{name: "every namespace", target: "/ui/jobs/web@prod?namespace=*", code: http.StatusOK, body: `data-wander-namespace="prod"`},
		{name: "another namespace", target: "/ui/jobs/web@prod?namespace=dev", code: http.StatusFound, location: "/ui/jobs/web?namespace=prod"},
		{name: "tab and region are kept", target: "/ui/jobs/web@prod/versions?namespace=dev&region=eu", code: http.StatusFound, location: "/ui/jobs/web/versions?namespace=prod&region=eu"},
		{name: "task group page", target: "/ui/jobs/web@prod/taskgroups/api?namespace=dev", code: http.StatusFound, location: "/ui/jobs/web/taskgroups/api?namespace=prod"},
		{name: "a job whose name is not a namespace suffix", target: "/ui/jobs/mail@example.com?namespace=dev", code: http.StatusOK, body: "mail@example.com"},
		{name: "a job that exists under the whole name", target: "/ui/jobs/batch@nightly?namespace=dev", code: http.StatusOK, body: "batch@nightly"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, handler := newRecordingCluster(t, responses)
			response := httptest.NewRecorder()
			NewJobsHandler(handler).ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.target, nil))

			must.Eq(t, test.code, response.Code)
			must.Eq(t, test.location, response.Header().Get("Location"))
			must.StrContains(t, response.Body.String(), test.body)
		})
	}
}

func TestJobWriteDoesNotFallBackToTheSuffixNamespace(t *testing.T) {
	cluster, handler := newRecordingCluster(t, map[string]string{
		"/v1/job/web": `{"ID":"web","Namespace":"prod"}`,
	})
	response := httptest.NewRecorder()
	NewJobsAPIHandler(handler).StopJob(response,
		httptest.NewRequest(http.MethodPost, "/api/jobs/web@prod/stop?namespace=dev", nil), "web@prod")

	must.NotEq(t, http.StatusOK, response.Code)
	requested := cluster.requested("/v1/job/")
	must.SliceNotEmpty(t, requested)
	for _, target := range requested {
		must.StrHasPrefix(t, "/v1/job/web@prod?", target)
		must.StrContains(t, target, "namespace=dev")
	}
}

func TestBaselineJobPageSelectsTheNamedNamespace(t *testing.T) {
	_, handler := newRecordingCluster(t, map[string]string{
		"/v1/job/web": `{"ID":"web","Name":"web","Namespace":"prod"}`,
	})
	response := httptest.NewRecorder()
	NewJobsHandler(handler).Detail(response, httptest.NewRequest(http.MethodGet, "/ui/jobs/web@prod", nil))

	must.Eq(t, http.StatusOK, response.Code)
	must.StrContains(t, response.Body.String(), `data-wander-namespace="prod"`)
}

func TestTaskGroupPageNamesTheResolvedJob(t *testing.T) {
	_, handler := newRecordingCluster(t, map[string]string{
		"/v1/job/web": `{"ID":"web","Namespace":"prod","TaskGroups":[{"Name":"api","Count":1}]}`,
	})
	response := httptest.NewRecorder()
	NewJobsHandler(handler).TaskGroup(response,
		httptest.NewRequest(http.MethodGet, "/ui/jobs/web@prod/taskgroups/api", nil))

	must.Eq(t, http.StatusOK, response.Code)
	must.StrNotContains(t, response.Body.String(), "web%40prod")
}

func TestLogsPageDoesNotRenderAnUnknownAllocation(t *testing.T) {
	_, handler := newRecordingCluster(t, nil)
	response := httptest.NewRecorder()
	NewAllocationLogsHandler(handler).ServeHTTP(response, httptest.NewRequest(http.MethodGet,
		"/ui/allocations/a%5Cfiles%5Cdownload%3Fz=/logs", nil))

	must.Eq(t, http.StatusNotFound, response.Code)
	must.StrNotContains(t, response.Body.String(), `hx-get="/ui/allocations/a\`)
}

func TestAllocationFileBytesAreRefusedToHTMX(t *testing.T) {
	for _, action := range []string{"download", "content"} {
		t.Run(action, func(t *testing.T) {
			cluster, handler := newRecordingCluster(t, nil)
			request := httptest.NewRequest(http.MethodGet, "/ui/allocations/a/files/"+action+"?path=/p", nil)
			request.Header.Set("HX-Request", "true")
			response := httptest.NewRecorder()
			NewAllocationsHandler(handler).Detail(response, request)

			must.Eq(t, http.StatusBadRequest, response.Code)
			must.SliceEmpty(t, cluster.requested("/v1/"))
		})
	}
}

func TestRestartToastIsOneJSONMessage(t *testing.T) {
	_, handler := newRecordingCluster(t, map[string]string{
		"/v1/allocation/alloc-1":                `{"ID":"alloc-1","Namespace":"default"}`,
		"/v1/client/allocation/alloc-1/restart": `{}`,
	})
	task := `t"}, "other": {"x": "`
	request := httptest.NewRequest(http.MethodPost, "/ui/allocations/alloc-1/restart",
		strings.NewReader(url.Values{"task": {task}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	NewAllocationsHandler(handler).Restart(response, request)

	must.Eq(t, http.StatusOK, response.Code)
	var events map[string]map[string]any
	must.NoError(t, json.Unmarshal([]byte(response.Header().Get("HX-Trigger")), &events))
	must.MapLen(t, 1, events)
	must.Eq(t, any("Restarted task "+task+"."), events["showToast"]["message"])
}

func TestExecSocketURLEncodesItsValues(t *testing.T) {
	source, err := os.ReadFile("../static/js/alpine-patterns.js")
	must.NoError(t, err)
	must.StrContains(t, string(source), "?task=${encodeURIComponent(this.selectedTask)}&command=${cmd}")
	must.StrContains(t, string(source), "/ui/allocations/${encodeURIComponent(this.allocId)}/exec/ws")
}

// '&' needs no escaping in a path but ends a value where an ID is put in a
// query.
func TestValidGeneratedID(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{id: "3b1c6f0e-8a52-4f0e-9d55-0c5b1f9f2a11", want: true},
		{id: "a&namespace=other"},
		{id: "a?x"},
		{id: "a/b"},
		{id: ".."},
		{id: ""},
	}
	for _, test := range tests {
		t.Run(test.id, func(t *testing.T) {
			must.Eq(t, test.want, validGeneratedID(test.id))
		})
	}
}

func TestClientEligibilityRefusesAnIDThatIsNotOne(t *testing.T) {
	for _, target := range []string{"a%26x", "a%3Fx", "a%23x", "%2E%2E"} {
		t.Run(target, func(t *testing.T) {
			cluster, handler := newRecordingCluster(t, nil)
			response := httptest.NewRecorder()
			NewClientsAPIHandler(handler).ServeHTTP(response, httptest.NewRequest(http.MethodPost,
				"/api/clients/"+target+"/eligibility", strings.NewReader("{}")))

			must.Eq(t, http.StatusNotFound, response.Code)
			must.SliceEmpty(t, cluster.requested("/v1/"))
		})
	}
}
