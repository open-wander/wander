package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/jobspartials"
)

func TestGetJobOverviewProjectsLiveSummaryAllocationsAndMetadata(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertMonitorQueryValue(t, r, "namespace", "team-a")
		assertMonitorQueryValue(t, r, "region", "west")
		assertRequestHeaderValue(t, r, "X-Nomad-Token", "browser-token")
		switch r.URL.Path {
		case "/v1/job/example":
			writeJSON(t, w, json.RawMessage(`{
				"ID":"example","Name":"Example","Status":"running","Type":"service","NodePool":"workers",
				"Meta":{"zeta":"last","alpha":"first"},
				"ParameterizedJob":{"Payload":"required","MetaRequired":["environment"]},
				"TaskGroups":[{"Name":"web","Count":1,
					"Volumes":{"cache":{"Type":"host","Source":"cache-data","ReadOnly":true,"PerAlloc":true}},
					"Tasks":[{"Name":"setup","Lifecycle":{"Hook":"prestart","Sidecar":false}}]
				}]
			}`))
		case "/v1/job/example/summary":
			writeJSON(t, w, json.RawMessage(`{"JobID":"example","Summary":{"web":{"Running":1,"Complete":2,"Failed":1}},"Children":{"Pending":1,"Running":2,"Dead":3}}`))
		case "/v1/job/example/allocations":
			writeJSON(t, w, json.RawMessage(`[
				{"ID":"allocation-1","TaskGroup":"web","NodeName":"node-a","ClientStatus":"complete","CreateTime":100},
				{"ID":"allocation-2","TaskGroup":"web","NodeName":"node-b","ClientStatus":"running","CreateTime":200},
				{"ID":"allocation-3","TaskGroup":"web","NodeName":"node-c","ClientStatus":"complete","CreateTime":300},
				{"ID":"allocation-4","TaskGroup":"web","NodeName":"node-d","ClientStatus":"complete","CreateTime":400},
				{"ID":"allocation-5","TaskGroup":"web","NodeName":"node-e","ClientStatus":"complete","CreateTime":500},
				{"ID":"allocation-6","TaskGroup":"web","NodeName":"node-f","ClientStatus":"running","CreateTime":600}
			]`))
		case "/v1/job/example/evaluations":
			writeJSON(t, w, json.RawMessage(`[
				{"ID":"evaluation-new","CreateTime":200,"FailedTGAllocs":{"web":{"NodesExhausted":2,"NodesAvailable":{"dc1":0}}}},
				{"ID":"evaluation-old","CreateTime":100,"FailedTGAllocs":{"old":{"NodesExhausted":9}}}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	handler := NewJobsHandler(newJobsTestHandler(t, backend.URL))
	detail, err := handler.getJobOverview(
		httptest.NewRequest(http.MethodGet, "/ui/jobs/example?namespace=team-a&region=west", nil),
		"example", "team-a", "browser-token",
	)
	if err != nil {
		t.Fatalf("get job overview: %v", err)
	}
	if detail.Allocations.Total() != 4 || detail.Allocations.Running != 1 || detail.Allocations.Unhealthy() != 1 {
		t.Fatalf("unexpected allocation summary: %#v", detail.Allocations)
	}
	if detail.Namespace != "team-a" || detail.Region != "west" {
		t.Fatalf("job detail lost request scope: %#v", detail)
	}
	if len(detail.Metadata) != 2 || detail.Metadata[0].Key != "alpha" || detail.Metadata[1].Key != "zeta" {
		t.Fatalf("metadata is not sorted: %#v", detail.Metadata)
	}
	checks := []struct {
		name  string
		valid bool
		value any
	}{
		{name: "recent allocations", valid: detail.RecentAllocationsAvailable && len(detail.RecentAllocations) == 5 && detail.RecentAllocations[0].ID == "allocation-6" && detail.RecentAllocations[4].ID == "allocation-2", value: detail.RecentAllocations},
		{name: "child-job summary", valid: detail.ChildJobs.Available && detail.ChildJobs.Total() == 6 && detail.ChildJobs.Running == 2, value: detail.ChildJobs},
		{name: "current placement failures", valid: detail.PlacementFailuresAvailable && len(detail.PlacementFailures) == 1 && detail.PlacementFailures[0].TaskGroup == "web" && !strings.Contains(detail.PlacementFailures[0].Reason, "9"), value: detail.PlacementFailures},
		{name: "scheduling and volumes", valid: detail.NodePool == "workers" && len(detail.Volumes) == 1 && detail.Volumes[0].Name == "cache" && detail.Volumes[0].ReadOnly && detail.Volumes[0].PerAllocation, value: detail},
		{name: "lifecycle", valid: len(detail.LifecycleTasks) == 1 && detail.LifecycleTasks[0].Task == "setup" && detail.LifecycleTasks[0].Hook == "prestart", value: detail.LifecycleTasks},
	}
	for _, check := range checks {
		if !check.valid {
			t.Errorf("unexpected %s projection: %#v", check.name, check.value)
		}
	}
}

func TestGetJobOverviewKeepsCoreDetailWhenOverviewReadsFail(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/job/example" {
			writeJSON(t, w, json.RawMessage(`{"ID":"example","Name":"Example","Status":"running","Type":"service","ParameterizedJob":{"Payload":"optional"}}`))
			return
		}
		http.Error(w, "overview unavailable", http.StatusServiceUnavailable)
	}))
	defer backend.Close()

	detail, err := NewJobsHandler(newJobsTestHandler(t, backend.URL)).getJobOverview(
		httptest.NewRequest(http.MethodGet, "/ui/jobs/example", nil), "example", "default", "",
	)
	if err != nil {
		t.Fatalf("overview read failures should not hide core detail: %v", err)
	}
	if detail == nil || detail.Name != "Example" {
		t.Fatalf("core detail was not preserved: %#v", detail)
	}
	if detail.Allocations.Available || detail.RecentAllocationsAvailable || detail.PlacementFailuresAvailable || detail.ChildJobs.Available {
		t.Fatalf("failed reads were reported as available: %#v", detail)
	}
}

func TestJobPlanAndRunPreserveHCLVariablesAndSubmission(t *testing.T) {
	const (
		definition = `variable "image" { type = string }
job "variable-job" { datacenters = ["dc1"] }`
		variables = `image = "busybox:stable"`
	)
	parseCalls := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/v1/jobs/parse":
			parseCalls++
			var request api.JobsParseRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode parse request: %v", err)
			}
			if request.JobHCL != definition || request.Variables != variables || !request.Canonicalize || request.HCLv1 {
				t.Errorf("unexpected parse request: %#v", request)
			}
			writeJSON(t, w, json.RawMessage(`{"ID":"variable-job"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/job/variable-job/plan":
			if r.URL.Query().Get("namespace") != "team-a" {
				t.Errorf("plan namespace = %q, want team-a", r.URL.Query().Get("namespace"))
			}
			writeJSON(t, w, json.RawMessage(`{}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/jobs":
			if r.URL.Query().Get("namespace") != "team-a" {
				t.Errorf("run namespace = %q, want team-a", r.URL.Query().Get("namespace"))
			}
			var request api.JobRegisterRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode registration request: %v", err)
			}
			if request.Job == nil || safeString(request.Job.ID) != "variable-job" {
				t.Errorf("unexpected registered job: %#v", request.Job)
			}
			if request.Submission == nil || request.Submission.Source != definition || request.Submission.Format != "hcl2" || request.Submission.Variables != variables {
				t.Errorf("unexpected job submission: %#v", request.Submission)
			}
			writeJSON(t, w, json.RawMessage(`{"EvalID":"eval-variable"}`))
		default:
			t.Errorf("unexpected API request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	handler := NewJobsHandler(newJobsTestHandler(t, backend.URL))
	requestBody, err := json.Marshal(PlanJobRequest{Definition: definition, Format: "hcl", Variables: variables})
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	for _, target := range []string{
		"/ui/jobs/_new/plan?namespace=team-a",
		"/ui/jobs/_new/run?namespace=team-a",
	} {
		request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(string(requestBody)))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status = %d; body: %s", target, response.Code, response.Body.String())
		}
	}
	if parseCalls != 2 {
		t.Fatalf("parse calls = %d, want 2", parseCalls)
	}
}

func TestJobRunRejectsVariablesForJSON(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("JSON variables reached backend: %s %s", r.Method, r.URL.String())
		http.NotFound(w, r)
	}))
	defer backend.Close()

	body := `{"definition":"{\"ID\":\"example\"}","format":"json","variables":"image = \"busybox\""}`
	request := httptest.NewRequest(http.MethodPost, "/ui/jobs/_new/run", strings.NewReader(body))
	response := httptest.NewRecorder()
	NewJobsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)

	assertHTTPResponse(t, response, http.StatusBadRequest, "variables are only supported for HCL")
}

func TestJobsRouteAPIStates(t *testing.T) {
	tests := []struct {
		name        string
		apiStatus   int
		apiBody     string
		permissions *UserPermissions
		wantStatus  int
		wantBody    string
	}{
		{
			name:       "success uses API job",
			apiStatus:  http.StatusOK,
			apiBody:    `[{"ID":"api-backed-job","Name":"API Backed Job","Status":"running","Type":"service","Priority":50}]`,
			wantStatus: http.StatusOK,
			wantBody:   "API Backed Job",
		},
		{
			name:       "empty API response renders empty state",
			apiStatus:  http.StatusOK,
			apiBody:    `[]`,
			wantStatus: http.StatusOK,
			wantBody:   "No jobs found",
		},
		{
			name:       "leaderless API renders unavailable state",
			apiStatus:  http.StatusInternalServerError,
			apiBody:    "No cluster leader",
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   "Cluster Unavailable",
		},
		{
			name:      "missing capability renders permission denied",
			apiStatus: http.StatusOK,
			apiBody:   `[]`,
			permissions: NewUserPermissions(&ACLTokenInfo{
				Token:      &api.ACLToken{Type: "client"},
				IsValid:    true,
				ACLEnabled: true,
			}),
			wantStatus: http.StatusForbidden,
			wantBody:   "Access Denied",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/jobs" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.apiStatus)
				_, _ = w.Write([]byte(test.apiBody))
			}))
			defer backend.Close()

			handler := newJobsTestHandler(t, backend.URL)
			request := httptest.NewRequest(http.MethodGet, "/ui/jobs", nil)
			if test.permissions != nil {
				request = request.WithContext(WithPermissions(request.Context(), test.permissions))
			}
			response := httptest.NewRecorder()

			NewJobsHandler(handler).ServeHTTP(response, request)

			assertHTTPResponse(t, response, test.wantStatus, test.wantBody)
		})
	}
}

func TestJobsListRendersAndFiltersParityFieldsFromOneAPIRead(t *testing.T) {
	apiCalls := 0
	requestedMetadata := ""
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/jobs":
			apiCalls++
			requestedMetadata = r.URL.Query().Get("meta")
			_, _ = w.Write([]byte(`[
			{"ID":"web-api","Name":"Web API","Namespace":"default","Datacenters":["dc1"],"NodePool":"default","Status":"running","Type":"service","Priority":50,"Meta":{"pack.name":"web-pack","pack.version":"1.2.3"},"JobSummary":{"Summary":{"web":{"Running":2,"Starting":1,"Failed":1}}}},
			{"ID":"web-batch","Name":"Web Batch","Namespace":"default","Datacenters":["dc1"],"NodePool":"default","Status":"pending","Type":"batch","Priority":40,"JobSummary":{"Summary":{"batch":{"Queued":1}}}},
			{"ID":"other-job","Name":"Other Job","Namespace":"default","Datacenters":["dc2"],"NodePool":"gpu","Status":"dead","Type":"system","Priority":30}
		]`))
		case "/v1/namespaces":
			_, _ = w.Write([]byte(`[{"Name":"default"}]`))
		case "/v1/regions":
			_, _ = w.Write([]byte(`["global"]`))
		default:
			t.Errorf("unexpected API path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	handler := newJobsTestHandler(t, backend.URL)
	target := "/ui/jobs?prefix=web&status=running&status=pending&type=service&type=batch&datacenter=dc1&node_pool=default&sort=name&dir=asc&per_page=25"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	NewJobsHandler(handler).ServeHTTP(response, request)

	if apiCalls != 1 {
		t.Fatalf("jobs list API calls = %d, want 1", apiCalls)
	}
	if requestedMetadata != "true" {
		t.Fatalf("jobs list metadata field = %q, want true", requestedMetadata)
	}
	assertHTTPResponse(t, response, http.StatusOK, "Web API")
	body := response.Body.String()
	for _, value := range []string{
		"Web Batch", "Namespace", "Datacenter", "Node Pool", "Task Groups",
		"Allocations", "2 running / 4 total", "1 pending · 0 complete · 1 unhealthy",
		"Pack · web-pack", "Nomad Pack: web-pack 1.2.3",
		"status=running", "status=pending", "type=service", "type=batch",
		"Rows per page", `name="per_page"`, `value="25" selected`, "per_page=25",
	} {
		if !strings.Contains(body, value) {
			t.Errorf("response does not contain %q", value)
		}
	}
	if strings.Contains(body, "Other Job") {
		t.Fatal("response includes job excluded by composed filters")
	}
	if strings.Count(body, "Pack ·") != 1 {
		t.Fatalf("Pack markers = %d, want only the metadata-backed job", strings.Count(body, "Pack ·"))
	}
	if !containsURLValues(body, "per_page=25", "sort=name") {
		t.Fatal("job sort URL does not preserve per_page=25")
	}
}

func TestJobsListCountsChildJobsForPeriodicAndParameterizedParents(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/jobs":
			_, _ = w.Write([]byte(`[
			{"ID":"nightly","Name":"nightly","Status":"running","Type":"batch","Periodic":true,"JobSummary":{"Summary":{"run":{}},"Children":{"Pending":0,"Running":0,"Dead":1}}},
			{"ID":"dispatcher","Name":"dispatcher","Status":"running","Type":"batch","ParameterizedJob":true,"JobSummary":{"Summary":{"run":{}},"Children":{"Pending":1,"Running":2,"Dead":0}}},
			{"ID":"web","Name":"web","Status":"running","Type":"service","JobSummary":{"Summary":{"web":{"Running":2}},"Children":{"Pending":0,"Running":0,"Dead":0}}}
		]`))
		case "/v1/namespaces":
			_, _ = w.Write([]byte(`[{"Name":"default"}]`))
		case "/v1/regions":
			_, _ = w.Write([]byte(`["global"]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	response := httptest.NewRecorder()
	NewJobsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ui/jobs?sort=name&dir=asc", nil))
	assertHTTPResponse(t, response, http.StatusOK, "nightly")

	rows := map[string]string{}
	for _, row := range strings.Split(response.Body.String(), "<tr ")[1:] {
		id, _, _ := strings.Cut(strings.TrimPrefix(row, `data-job-id="`), `"`)
		rows[id] = row
	}
	for id, want := range map[string][]string{
		"nightly":    {"0 running / 1 child", "0 pending · 1 dead"},
		"dispatcher": {"2 running / 3 children", "1 pending · 0 dead"},
		"web":        {"2 running / 2 total", "0 pending · 0 complete · 0 unhealthy"},
	} {
		row, ok := rows[id]
		if !ok {
			t.Fatalf("no row for %s", id)
		}
		for _, expected := range want {
			if !strings.Contains(row, expected) {
				t.Errorf("%s row does not contain %q", id, expected)
			}
		}
	}
	if strings.Contains(rows["web"], "child") {
		t.Error("an ordinary job is counted as a parent")
	}
}

func TestSummarizeChildJobs(t *testing.T) {
	summary := &api.JobSummary{Children: &api.JobChildrenSummary{Pending: 1, Running: 2, Dead: 3}}
	for _, test := range []struct {
		name    string
		summary *api.JobSummary
		parent  bool
		want    jobspartials.ChildJobSummary
	}{
		{name: "parent", summary: summary, parent: true, want: jobspartials.ChildJobSummary{Applicable: true, Available: true, Pending: 1, Running: 2, Dead: 3}},
		{name: "parent without children yet", summary: &api.JobSummary{}, parent: true, want: jobspartials.ChildJobSummary{Applicable: true, Available: true}},
		{name: "parent without a summary", parent: true, want: jobspartials.ChildJobSummary{Applicable: true}},
		{name: "ordinary job", summary: summary, want: jobspartials.ChildJobSummary{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := summarizeChildJobs(test.summary, test.parent)
			if got.Applicable != test.want.Applicable || got.Available != test.want.Available ||
				got.Pending != test.want.Pending || got.Running != test.want.Running || got.Dead != test.want.Dead {
				t.Fatalf("summarizeChildJobs = %+v, want %+v", got, test.want)
			}
		})
	}
}

func containsURLValues(body string, values ...string) bool {
	for _, attribute := range strings.Split(body, `hx-get="`) {
		url, _, _ := strings.Cut(attribute, `"`)
		if strings.HasPrefix(url, "/ui/jobs?") {
			matches := true
			for _, value := range values {
				matches = matches && strings.Contains(url, value)
			}
			if matches {
				return true
			}
		}
	}
	return false
}

func TestJobListFilterHelpers(t *testing.T) {
	filters := parseJobListFilters(url.Values{
		"status": {"running,pending", "running"},
		"type":   {"service", "batch"},
	})
	if strings.Join(filters.Statuses, ",") != "running,pending" {
		t.Fatalf("unexpected normalized statuses: %#v", filters.Statuses)
	}
	if strings.Join(filters.Types, ",") != "service,batch" {
		t.Fatalf("unexpected normalized types: %#v", filters.Types)
	}

	summary := summarizeJobAllocations(&api.JobSummary{Summary: map[string]api.TaskGroupSummary{
		"api":    {Running: 2, Starting: 1},
		"worker": {Complete: 3, Lost: 1},
	}})
	if !summary.Available || summary.TaskGroups != 2 || summary.Total() != 7 || summary.Unhealthy() != 1 {
		t.Fatalf("unexpected allocation summary: %#v", summary)
	}
	if summarizeJobAllocations(nil).Available {
		t.Fatal("missing allocation summary reported as available")
	}
}

func TestGetLiveJobDefinitionProvidesHCLAndJSON(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/job/example":
			_, _ = w.Write([]byte(`{"ID":"example","Name":"example","Version":3,"JobModifyIndex":42}`))
		case "/v1/job/example/submission":
			_, _ = w.Write([]byte(`{"Source":"job \"example\" {}","Format":"hcl2","Variables":"image = \"busybox:stable\""}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	handler := newJobsTestHandler(t, backend.URL)
	definition, err := NewJobsHandler(handler).getLiveJobDefinition(
		httptest.NewRequest(http.MethodGet, "/ui/jobs/example/definition", nil),
		"example",
	)
	if err != nil {
		t.Fatalf("get live job definition: %v", err)
	}
	if definition.Format != "hcl" || definition.HCLContent != `job "example" {}` {
		t.Fatalf("unexpected HCL definition: %#v", definition)
	}
	if definition.Variables != `image = "busybox:stable"` || definition.ModifyIndex != 42 || !definition.CanEdit {
		t.Fatalf("definition edit metadata was not retained: %#v", definition)
	}
	if !strings.Contains(definition.JSONContent, `"ID": "example"`) {
		t.Fatalf("JSON definition does not contain the live job: %s", definition.JSONContent)
	}
}

func TestExistingJobRunEnforcesIdentityAndModifyIndex(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/v1/jobs" {
			t.Fatalf("unexpected API request: %s %s", r.Method, r.URL.String())
		}
		assertMonitorQueryValue(t, r, "namespace", "team-a")
		var request api.JobRegisterRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode registration request: %v", err)
		}
		if !request.EnforceIndex || request.JobModifyIndex != 42 {
			t.Fatalf("registration did not enforce modify index: %#v", request)
		}
		writeJSON(t, w, json.RawMessage(`{"EvalID":"eval-edit"}`))
	}))
	defer backend.Close()

	body := `{"definition":"{\"ID\":\"example\"}","format":"json","modifyIndex":42}`
	request := httptest.NewRequest(http.MethodPost, "/ui/jobs/example/run?namespace=team-a", strings.NewReader(body))
	response := httptest.NewRecorder()
	NewJobsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)

	assertHTTPResponse(t, response, http.StatusOK, `"jobId":"example"`)
}

func TestExistingJobPlanAndRunRejectWrongIdentity(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("mismatched job reached the API: %s %s", r.Method, r.URL.String())
	}))
	defer backend.Close()

	body := `{"definition":"{\"ID\":\"other\"}","format":"json","modifyIndex":42}`
	for _, action := range []string{"plan", "run"} {
		request := httptest.NewRequest(http.MethodPost, "/ui/jobs/example/"+action, strings.NewReader(body))
		response := httptest.NewRecorder()
		NewJobsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)
		assertHTTPResponse(t, response, http.StatusBadRequest, `does not match the job being edited`)
	}
}

func TestExistingJobRunRequiresModifyIndex(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unversioned edit reached the API: %s %s", r.Method, r.URL.String())
	}))
	defer backend.Close()

	body := `{"definition":"{\"ID\":\"example\"}","format":"json"}`
	request := httptest.NewRequest(http.MethodPost, "/ui/jobs/example/run", strings.NewReader(body))
	response := httptest.NewRecorder()
	NewJobsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)
	assertHTTPResponse(t, response, http.StatusBadRequest, `modify index is required`)
}

func TestScaleTaskGroupOutcomes(t *testing.T) {
	tests := []struct {
		name        string
		count       string
		apiStatus   int
		permissions *UserPermissions
		wantStatus  int
		wantBody    string
		wantAPICall bool
	}{
		{
			name:        "success",
			count:       "2",
			apiStatus:   http.StatusOK,
			wantStatus:  http.StatusOK,
			wantBody:    "scaled to 2 instance(s)",
			wantAPICall: true,
		},
		{
			name:        "cluster rejects request",
			count:       "2",
			apiStatus:   http.StatusInternalServerError,
			wantStatus:  http.StatusBadGateway,
			wantBody:    "cluster rejected the scale request",
			wantAPICall: true,
		},
		{
			name:       "invalid lower bound",
			count:      "-1",
			apiStatus:  http.StatusOK,
			wantStatus: http.StatusBadRequest,
			wantBody:   "Invalid count value",
		},
		{
			name:      "permission denied",
			count:     "2",
			apiStatus: http.StatusOK,
			permissions: NewUserPermissions(&ACLTokenInfo{
				Token:      &api.ACLToken{Type: "client"},
				IsValid:    true,
				ACLEnabled: true,
			}),
			wantStatus: http.StatusForbidden,
			wantBody:   "Permission denied",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			apiCalled := false
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				apiCalled = true
				if r.Method != http.MethodPut || r.URL.Path != "/v1/job/example/scale" {
					t.Errorf("unexpected API request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.apiStatus)
				if test.apiStatus == http.StatusOK {
					_, _ = w.Write([]byte(`{"EvalID":"eval-1"}`))
				} else {
					_, _ = w.Write([]byte(`{"error":"scale failed"}`))
				}
			}))
			defer backend.Close()

			handler := newJobsTestHandler(t, backend.URL)
			request := httptest.NewRequest(
				http.MethodPost,
				"/ui/jobs/example/taskgroups/web/scale",
				strings.NewReader("count="+test.count),
			)
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if test.permissions != nil {
				request = request.WithContext(WithPermissions(request.Context(), test.permissions))
			}
			response := httptest.NewRecorder()

			NewJobsHandler(handler).ServeHTTP(response, request)

			assertHTTPResponse(t, response, test.wantStatus, test.wantBody)
			if apiCalled != test.wantAPICall {
				t.Fatalf("API called = %t, want %t", apiCalled, test.wantAPICall)
			}
		})
	}
}

func assertHTTPResponse(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantBody string) {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, wantStatus, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), wantBody) {
		t.Fatalf("body does not contain %q: %s", wantBody, response.Body.String())
	}
}

func TestCheckedUint64ToInt(t *testing.T) {
	if got, ok := checkedUint64ToInt(42); !ok || got != 42 {
		t.Fatalf("checkedUint64ToInt(42) = (%d, %t)", got, ok)
	}
	tooLarge := uint64(^uint(0)>>1) + 1
	if _, ok := checkedUint64ToInt(tooLarge); ok {
		t.Fatalf("checkedUint64ToInt(%d) unexpectedly succeeded", tooLarge)
	}
}

func newJobsTestHandler(t *testing.T, address string) *Handler {
	t.Helper()
	config := api.DefaultConfig()
	config.Address = address
	client, err := api.NewClient(config)
	if err != nil {
		t.Fatalf("create API client: %v", err)
	}
	handler := NewHandler(hclog.NewNullLogger())
	handler.nomadClient = client
	return handler
}

func TestProjectJobUI(t *testing.T) {
	tests := []struct {
		name      string
		in        *api.JobUIConfig
		wantNil   bool
		wantLinks []string
	}{
		{name: "nil", in: nil, wantNil: true},
		{name: "empty block", in: &api.JobUIConfig{}, wantNil: true},
		{name: "only unsafe link", in: &api.JobUIConfig{Links: []*api.JobUILink{{Label: "x", URL: "javascript:alert(1)"}}}, wantNil: true},
		{name: "nil link skipped", in: &api.JobUIConfig{Description: "d", Links: []*api.JobUILink{nil}}},
		{name: "unsafe dropped", in: &api.JobUIConfig{Description: "d", Links: []*api.JobUILink{
			{Label: "bad", URL: "javascript:alert(1)"}, {Label: "mail", URL: "mailto:a@example.com"},
			{Label: "good", URL: "http://example.com"},
		}}, wantLinks: []string{"http://example.com"}},
		{name: "upper case scheme kept", in: &api.JobUIConfig{Links: []*api.JobUILink{{Label: "u", URL: "HTTPS://Example.com"}}}, wantLinks: []string{"HTTPS://Example.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := projectJobUI(tt.in)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("got nil")
			}
			var urls []string
			for _, l := range got.Links {
				urls = append(urls, l.URL)
			}
			if strings.Join(urls, ",") != strings.Join(tt.wantLinks, ",") {
				t.Fatalf("links = %v, want %v", urls, tt.wantLinks)
			}
		})
	}
}

func TestJobPageRendersUIBlockThroughRouter(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/acl/token/self":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("ACL support disabled"))
		case "/v1/job/example":
			writeJSON(t, w, json.RawMessage(`{"ID":"example","Name":"Example","Status":"running","Type":"service",
				"Ui":{"Description":"# Title\n<script>x</script>","Links":[{"Label":"<b>Docs</b>","Url":"https://example.com/docs"}]}}`))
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
	router.ServeHTTP(rec, requestWithToken(http.MethodGet, "/ui/jobs/example"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"<h1>Title</h1>", "&lt;b&gt;Docs&lt;/b&gt;", `href="https://example.com/docs"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(body, "<script>x</script>") {
		t.Error("body contains live script from description")
	}
}
