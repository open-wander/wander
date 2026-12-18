package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetJobOverviewListsJobLaunches(t *testing.T) {
	// manyChildren exceeds the launch limit so the bound and the reported
	// total can both be checked.
	manyChildren := make([]string, 0, jobLaunchesLimit+5)
	for i := range jobLaunchesLimit + 5 {
		manyChildren = append(manyChildren, fmt.Sprintf(`{"ID":"parent/periodic-%03d","ParentID":"parent","Status":"dead","SubmitTime":%d}`, i, i+1))
	}

	tests := []struct {
		name          string
		parent        string
		children      string
		childrenCode  int
		wantAvailable bool
		wantIDs       []string
		wantTotal     int
		wantListRead  bool
	}{
		{
			name:   "newest first and only true children",
			parent: `{"ID":"parent","Name":"parent","Type":"batch","Periodic":{"Enabled":true,"Spec":"@hourly"}}`,
			children: `[
				{"ID":"parent/periodic-1","ParentID":"parent","Status":"dead","SubmitTime":1000,"JobSummary":{"Summary":{"run":{"Complete":1}}}},
				{"ID":"parent/periodic-3","ParentID":"parent","Status":"running","SubmitTime":3000},
				{"ID":"parent/not-a-child","ParentID":"","Status":"running","SubmitTime":9000},
				{"ID":"parent/periodic-2","ParentID":"parent","Status":"pending","SubmitTime":2000}
			]`,
			childrenCode:  http.StatusOK,
			wantAvailable: true,
			wantIDs:       []string{"parent/periodic-3", "parent/periodic-2", "parent/periodic-1"},
			wantTotal:     3,
			wantListRead:  true,
		},
		{
			name:          "bounded to the most recent",
			parent:        `{"ID":"parent","Name":"parent","Type":"batch","ParameterizedJob":{}}`,
			children:      "[" + strings.Join(manyChildren, ",") + "]",
			childrenCode:  http.StatusOK,
			wantAvailable: true,
			wantIDs:       []string{fmt.Sprintf("parent/periodic-%03d", jobLaunchesLimit+4)},
			wantTotal:     jobLaunchesLimit + 5,
			wantListRead:  true,
		},
		{
			name:          "list failure is reported as unavailable",
			parent:        `{"ID":"parent","Name":"parent","Type":"batch","ParameterizedJob":{}}`,
			childrenCode:  http.StatusInternalServerError,
			wantAvailable: false,
			wantListRead:  true,
		},
		{
			name:          "not read for jobs without children",
			parent:        `{"ID":"parent","Name":"parent","Type":"service"}`,
			childrenCode:  http.StatusOK,
			children:      `[]`,
			wantAvailable: false,
			wantListRead:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listRead := false
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/job/parent":
					writeJSON(t, w, json.RawMessage(tt.parent))
				case "/v1/jobs":
					listRead = true
					assertMonitorQueryValue(t, r, "namespace", "team-a")
					assertMonitorQueryValue(t, r, "prefix", "parent/")
					assertRequestHeaderValue(t, r, "X-Nomad-Token", "browser-token")
					if tt.childrenCode != http.StatusOK {
						http.Error(w, "list failed", tt.childrenCode)
						return
					}
					writeJSON(t, w, json.RawMessage(tt.children))
				default:
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()

			detail, err := NewJobsHandler(newJobsTestHandler(t, backend.URL)).getJobOverview(
				httptest.NewRequest(http.MethodGet, "/ui/jobs/parent?namespace=team-a", nil),
				"parent", "team-a", "browser-token",
			)
			if err != nil {
				t.Fatalf("get job overview: %v", err)
			}
			if listRead != tt.wantListRead {
				t.Fatalf("child list read = %t, want %t", listRead, tt.wantListRead)
			}
			launches := detail.ChildJobs
			if launches.LaunchesAvailable != tt.wantAvailable {
				t.Fatalf("launches available = %t, want %t", launches.LaunchesAvailable, tt.wantAvailable)
			}
			if !tt.wantAvailable {
				if len(launches.Launches) != 0 {
					t.Fatalf("unavailable launches still listed: %#v", launches.Launches)
				}
				return
			}
			if launches.LaunchesTotal != tt.wantTotal {
				t.Errorf("launches total = %d, want %d", launches.LaunchesTotal, tt.wantTotal)
			}
			if len(launches.Launches) > jobLaunchesLimit {
				t.Errorf("listed %d launches, limit is %d", len(launches.Launches), jobLaunchesLimit)
			}
			for i, id := range tt.wantIDs {
				if i >= len(launches.Launches) || launches.Launches[i].ID != id {
					t.Fatalf("launch %d = %#v, want %q", i, launches.Launches, id)
				}
			}
			first := launches.Launches[0]
			if want := "/ui/jobs/" + strings.ReplaceAll(first.ID, "/", "%2F") + "?namespace=team-a&region=global"; first.DetailURL != want {
				t.Errorf("launch detail URL = %q, want %q", first.DetailURL, want)
			}
			if first.Submitted.IsZero() {
				t.Error("launch submit time was not projected")
			}
		})
	}
}
