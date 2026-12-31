package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

const filterRefusal = `failed to read filter expression: 1:4 (3): no match found, expected: "<", "=="`

func TestJobsListShowsRefusedFilter(t *testing.T) {
	tests := []struct {
		name       string
		apiStatus  int
		query      string
		htmxTarget string
		wantStatus int
		wantReason bool
	}{
		{name: "full page", apiStatus: 400, query: "?filter=%3D%3D&search=web", wantStatus: 400, wantReason: true},
		{name: "htmx navigation", apiStatus: 400, query: "?filter=%3D%3D&search=web", htmxTarget: "main-content", wantStatus: 400, wantReason: true},
		{name: "bad request without a filter", apiStatus: 400, wantStatus: 500},
		{name: "forbidden with a filter", apiStatus: 403, query: "?filter=%3D%3D", wantStatus: 500},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/jobs" {
					http.Error(w, filterRefusal, tc.apiStatus)
					return
				}
				_, _ = w.Write([]byte(`[]`))
			}))
			defer backend.Close()

			request := httptest.NewRequest(http.MethodGet, "/ui/jobs"+tc.query, nil)
			if tc.htmxTarget != "" {
				request.Header.Set("HX-Request", "true")
				request.Header.Set("HX-Target", tc.htmxTarget)
			}
			response := httptest.NewRecorder()
			NewJobsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)

			must.Eq(t, tc.wantStatus, response.Code)
			body := response.Body.String()
			must.Eq(t, tc.wantReason, strings.Contains(body, "no match found, expected: &#34;&lt;&#34;"))
			must.StrNotContains(t, body, `expected: "<"`)
			if tc.wantReason {
				must.StrContains(t, response.Header().Get("Content-Type"), "text/html")
				must.StrContains(t, body, `value="web"`)
				must.StrNotContains(t, body, "No jobs found")
				must.Eq(t, tc.htmxTarget == "", strings.Contains(strings.ToLower(body), "<!doctype html>"))
			}
		})
	}
}

func TestVariablePagesDoNotLinkToMissingJobs(t *testing.T) {
	const missing, present = "gone", "web"
	link := func(job string) string { return `href="/ui/jobs/` + job }

	tests := []struct {
		name       string
		jobsStatus int
		wantLink   bool // to the missing job
	}{
		{name: "job does not exist", jobsStatus: 200},
		{name: "jobs could not be read", jobsStatus: 500, wantLink: true},
		{name: "jobs may not be read", jobsStatus: 403, wantLink: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var filter string
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := r.URL.Path
				if tc.jobsStatus != 200 && (path == "/v1/jobs" || strings.HasPrefix(path, "/v1/job/")) {
					http.Error(w, "refused", tc.jobsStatus)
					return
				}
				switch path {
				case "/v1/vars":
					_, _ = w.Write([]byte(`[
						{"Namespace":"default","Path":"nomad/jobs/gone"},
						{"Namespace":"default","Path":"nomad/jobs/web/group"},
						{"Namespace":"other","Path":"nomad/jobs/web"},
						{"Namespace":"default","Path":"plain"}]`))
				case "/v1/jobs":
					filter = r.URL.Query().Get("filter")
					_, _ = w.Write([]byte(`[{"ID":"web","Namespace":"default"}]`))
				case "/v1/var/nomad/jobs/gone":
					_, _ = w.Write([]byte(`{"Namespace":"default","Path":"nomad/jobs/gone","Items":{}}`))
				case "/v1/var/nomad/jobs/web":
					_, _ = w.Write([]byte(`{"Namespace":"default","Path":"nomad/jobs/web","Items":{}}`))
				case "/v1/job/web":
					_, _ = w.Write([]byte(`{"ID":"web","Namespace":"default"}`))
				case "/v1/job/gone":
					http.Error(w, "job not found", http.StatusNotFound)
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			}))
			defer backend.Close()
			handler := NewVariablesHandler(newJobsTestHandler(t, backend.URL))
			get := func(target string) string {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
				must.Eq(t, http.StatusOK, response.Code)
				return response.Body.String()
			}

			list := get("/ui/variables")
			must.Eq(t, tc.wantLink, strings.Contains(list, link(missing)))
			// The job of the same name in another namespace does not exist.
			wantWeb := 1
			if tc.wantLink {
				wantWeb = 2
			}
			must.Eq(t, wantWeb, strings.Count(list, link(present)))
			if tc.jobsStatus == 200 {
				must.Eq(t, `ID == "gone" or ID == "web" or ID == "web"`, filter)
				must.StrContains(t, list, "This job does not exist")
			}

			detail := get("/ui/variables/nomad%2Fjobs%2Fgone")
			must.Eq(t, tc.wantLink, strings.Contains(detail, link(missing)))
			must.Eq(t, !tc.wantLink, strings.Contains(detail, "does not exist"))
			must.StrContains(t, get("/ui/variables/nomad%2Fjobs%2Fweb"), link(present))
		})
	}
}

func TestUnlinkCollectedAllocations(t *testing.T) {
	const kept, collected = "aaaaaaaa-0000-0000-0000-000000000001", "bbbbbbbb-0000-0000-0000-000000000002"

	history := func() allocationspartials.AllocationHistory {
		return allocationHistory(&api.Allocation{
			PreviousAllocation:    collected,
			NextAllocation:        kept,
			PreemptedByAllocation: collected,
			RescheduleTracker: &api.RescheduleTracker{Events: []*api.RescheduleEvent{
				{PrevAllocID: collected, RescheduleTime: 2}, {PrevAllocID: kept, RescheduleTime: 1},
			}},
		}, "team", "global")
	}

	for _, status := range []int{http.StatusOK, http.StatusInternalServerError} {
		calls := 0
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			must.Eq(t, "/v1/allocations", r.URL.Path)
			must.Eq(t, "team", r.URL.Query().Get("namespace"))
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode([]*api.AllocationListStub{{ID: kept}})
		}))
		handler := newJobsTestHandler(t, backend.URL)
		got := history()
		NewAllocationsHandler(handler).unlinkCollectedAllocations(handler.nomadClient, &got, api.QueryOptions{Namespace: "team"})
		backend.Close()
		must.Eq(t, 1, calls)

		linked := status != http.StatusOK
		must.Eq(t, linked, got.Previous.URL != "")
		must.Eq(t, linked, got.Reschedules[0].PreviousAllocation.URL != "")
		must.Eq(t, collected, got.Previous.ID)
		must.NotEq(t, "", got.Next.URL)
		must.NotEq(t, "", got.Reschedules[1].PreviousAllocation.URL)
		must.NotEq(t, "", got.PreemptedBy.URL)
	}

	// An allocation without history costs no request.
	empty := allocationspartials.AllocationHistory{}
	NewAllocationsHandler(newJobsTestHandler(t, "http://127.0.0.1:1")).unlinkCollectedAllocations(nil, &empty, api.QueryOptions{})
}

func TestIDFilter(t *testing.T) {
	must.Eq(t, `ID == "a"`, idFilter([]string{"a"}))
	must.Eq(t, `ID == "a" or ID == "b\"c"`, idFilter([]string{"a", `b"c`}))
}
