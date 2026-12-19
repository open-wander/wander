package jobspartials

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

func TestJobOverviewRendersLiveSummaryRecentAllocationsAndMetadata(t *testing.T) {
	job := JobDetail{
		ID:        "example",
		Name:      "example",
		Type:      "batch",
		NodePool:  "workers",
		AllAtOnce: true,
		Allocations: AllocationSummary{
			Available: true,
			Running:   1,
			Complete:  2,
			Failed:    1,
		},
		RecentAllocationsAvailable: true,
		RecentAllocations: []JobAllocation{{
			ID: "allocation-123456", ShortID: "allocati", TaskGroup: "web", NodeName: "node-a", Status: "running", Created: time.Now(),
		}},
		PlacementFailuresAvailable: true,
		PlacementFailures:          []PlacementFailure{{TaskGroup: "web", Reason: "2 nodes exhausted"}},
		ChildJobs:                  ChildJobSummary{Applicable: true, Available: true, Pending: 1, Running: 2, Dead: 3},
		PeriodicDetails:            &PeriodicDetails{Enabled: true, Specs: []string{"0 * * * *"}, TimeZone: "UTC", ProhibitOverlap: true},
		Parameterized:              &ParameterizedJob{Payload: "required", MetaRequired: []string{"environment"}},
		Multiregion:                []JobRegion{{Name: "west", Count: 2, Datacenters: []string{"dc1"}, NodePool: "workers"}},
		Volumes:                    []JobVolume{{TaskGroup: "web", Name: "cache", Type: "host", Source: "cache-data", ReadOnly: true, PerAllocation: true}},
		LifecycleTasks:             []JobLifecycleTask{{TaskGroup: "web", Task: "setup", Hook: "prestart"}},
		Metadata:                   []JobMetadata{{Key: "alpha", Value: "first"}, {Key: "zeta", Value: "last"}},
	}
	html := renderJobDetail(t, job)
	for _, expected := range []string{
		"Recent Allocations", "/ui/allocations/allocation-123456",
		"node-a", "Placement Failures", "2 nodes exhausted", "Child Jobs", "Scheduling", "workers",
		"All At Once", "Periodic Enabled", "Periodic Schedule", "0 * * * *", "Required Dispatch Metadata", "environment",
		"west", "Volumes", "cache-data", "read-only, per allocation", "Task Lifecycle", "prestart",
		"Metadata", "alpha", "first", "zeta", "last",
	} {
		if !strings.Contains(html, expected) {
			t.Errorf("rendered overview does not contain %q", expected)
		}
	}
	if strings.Index(html, "alpha") > strings.Index(html, "zeta") {
		t.Fatal("metadata did not render in deterministic order")
	}
}

func TestJobOverviewRendersTruthfulEmptyAndUnavailableStates(t *testing.T) {
	unavailable := renderJobDetail(t, JobDetail{ID: "unavailable", Name: "unavailable"})
	for _, expected := range []string{"Allocation summary is temporarily unavailable", "Recent allocations are temporarily unavailable", "Placement status is temporarily unavailable", "No metadata configured"} {
		if !strings.Contains(unavailable, expected) {
			t.Errorf("unavailable overview does not contain %q", expected)
		}
	}
	if strings.Contains(unavailable, "This section will display job constraints") {
		t.Fatal("overview still renders the fabricated constraints placeholder")
	}
	parentUnavailable := renderJobDetail(t, JobDetail{ID: "parent", Name: "parent", ChildJobs: ChildJobSummary{Applicable: true}})
	if !strings.Contains(parentUnavailable, "Child-job totals are temporarily unavailable") {
		t.Fatal("parent overview does not render the child-job unavailable state")
	}

	empty := renderJobDetail(t, JobDetail{
		ID: "empty", Name: "empty", Allocations: AllocationSummary{Available: true},
		RecentAllocationsAvailable: true, PlacementFailuresAvailable: true,
	})
	for _, expectation := range []struct {
		text    string
		present bool
	}{
		{text: "This job has no allocations", present: true},
		{text: "temporarily unavailable", present: false},
		{text: "Child Jobs", present: false},
		{text: "Scheduling", present: false},
		{text: "Task Lifecycle", present: false},
		{text: ">Volumes<", present: false},
	} {
		if strings.Contains(empty, expectation.text) != expectation.present {
			t.Errorf("empty overview presence of %q = %t, want %t", expectation.text, !expectation.present, expectation.present)
		}
	}
}

func TestParameterizedJobRendersDispatchContract(t *testing.T) {
	job := JobDetail{
		ID:     "example",
		Name:   "example",
		Status: "running",
		Parameterized: &ParameterizedJob{
			Payload:      "required",
			MetaRequired: []string{"environment"},
			MetaOptional: []string{"version"},
		},
	}
	html := renderJobDetail(t, job)
	for _, expected := range []string{
		`>Dispatch<`,
		`hx-post="/api/jobs/example/dispatch"`,
		`name="meta.environment" required`,
		`name="meta.version"`,
		`name="payload"`,
		`maxlength="16384"`,
		`hx-post="/api/jobs/example/purge"`,
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered detail does not contain %q: %s", expected, html)
		}
	}
	if strings.Contains(html, ">Run<") {
		t.Fatalf("parameterized parent should offer Dispatch instead of Run: %s", html)
	}
}

func TestJobDetailPreservesNamespaceAndRegionInNavigationAndActions(t *testing.T) {
	job := JobDetail{
		ID: "example", Name: "example", Status: "running",
		Namespace: "team-a", Region: "west",
		TaskGroups: []TaskGroupSummary{{Name: "web"}},
	}
	html := renderJobDetail(t, job)
	for _, expected := range []string{
		`/ui/jobs/example/allocations?namespace=team-a&amp;region=west`,
		`/ui/jobs/example/taskgroups/web?namespace=team-a&amp;region=west`,
		`/api/jobs/example/stop?namespace=team-a&amp;region=west`,
		`/api/jobs/example/purge?namespace=team-a&amp;region=west`,
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered detail lost scope from %q: %s", expected, html)
		}
	}
}

func TestForbiddenPayloadOmitsPayloadField(t *testing.T) {
	job := JobDetail{
		ID:            "example",
		Name:          "example",
		Parameterized: &ParameterizedJob{Payload: "forbidden"},
	}
	html := renderJobDetail(t, job)
	if strings.Contains(html, `name="payload"`) {
		t.Fatalf("forbidden payload job rendered a payload field: %s", html)
	}
}

func TestPeriodicJobRendersForceLaunchContract(t *testing.T) {
	job := JobDetail{ID: "periodic", Name: "periodic", Status: "running", Periodic: true}
	html := renderJobDetail(t, job)
	for _, expected := range []string{
		`>Force Launch<`,
		`hx-post="/api/jobs/periodic/periodic/force"`,
		`Launch <strong class="text-neutral-900 dark:text-neutral-100">periodic</strong> immediately`,
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered periodic detail does not contain %q: %s", expected, html)
		}
	}
	if strings.Contains(html, ">Run<") || strings.Contains(html, ">Dispatch<") {
		t.Fatalf("periodic parent should offer Force Launch instead of Run or Dispatch: %s", html)
	}
}

func renderJobDetail(t *testing.T, job JobDetail) string {
	t.Helper()
	var output bytes.Buffer
	if err := DetailContent(job).Render(context.Background(), &output); err != nil {
		t.Fatalf("render job detail: %v", err)
	}
	return output.String()
}

func TestDetailContentJobUIBlock(t *testing.T) {
	job := JobDetail{ID: "example", Name: "example", Status: "running", Type: "service", UI: &JobUI{
		// goldmark alone would keep the javascript: href; only the sanitiser
		// removes it, so this pins the sanitiser to the template path.
		Description: "**bold** <script>alert(1)</script> [click](javascript:alert(2))",
		Links: []JobUILink{
			{Label: "<b>x</b>", URL: "https://example.com/docs"},
			{Label: "Runbook", URL: "http://example.com/run"},
		},
	}}
	body := renderJobDetail(t, job)
	for _, want := range []string{
		"data-job-ui", "<strong>bold</strong>",
		"&lt;b&gt;x&lt;/b&gt;", `href="https://example.com/docs"`,
		`href="http://example.com/run"`, ">Runbook</a>",
		`rel="noopener noreferrer"`, `target="_blank"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	for _, bad := range []string{"<b>x</b>", "<script>alert(1)", "javascript:"} {
		if strings.Contains(body, bad) {
			t.Errorf("body contains live %q", bad)
		}
	}
}

func TestDetailContentWithoutJobUIBlock(t *testing.T) {
	body := renderJobDetail(t, JobDetail{ID: "example", Name: "example", Status: "running", Type: "service"})
	if strings.Contains(body, "data-job-ui") {
		t.Fatal("job without a ui block rendered a ui section")
	}
}

func TestJobDetailHeaderShowsExecOnlyWithTargets(t *testing.T) {
	target := allocationspartials.ExecTarget{
		TaskGroup: "web", Task: "app", AllocID: "alloc-a", AllocName: "example.web[0]",
		URL: "/ui/allocations/alloc-a/exec?namespace=team-a&task=app",
	}
	tests := []struct {
		name     string
		targets  []allocationspartials.ExecTarget
		wantExec bool
	}{
		{name: "no running task", targets: nil, wantExec: false},
		{name: "running task", targets: []allocationspartials.ExecTarget{target}, wantExec: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			html := renderJobDetail(t, JobDetail{ID: "example", Name: "example", Type: "service", Status: "running", ExecTargets: test.targets})
			if got := strings.Contains(html, "data-exec-launch"); got != test.wantExec {
				t.Fatalf("exec action shown = %v, want %v", got, test.wantExec)
			}
		})
	}
}

func TestJobOverviewJobLaunchesAndParentLink(t *testing.T) {
	launch := JobSummary{
		ID: "parent/periodic-<1>", Status: "running", Submitted: time.Now(),
		DetailURL:   "/ui/jobs/parent%2Fperiodic-%3C1%3E?namespace=team-a",
		Allocations: AllocationSummary{Available: true, Running: 1},
	}
	tests := []struct {
		name    string
		job     JobDetail
		present []string
		absent  []string
	}{
		{
			name: "launches listed with escaped links",
			job: JobDetail{ID: "parent", Name: "parent", Namespace: "team-a", ChildJobs: ChildJobSummary{
				Applicable: true, LaunchesAvailable: true, LaunchesTotal: 1, Launches: []JobSummary{launch},
			}},
			present: []string{"Job Launches", `href="/ui/jobs/parent%2Fperiodic-%3C1%3E?namespace=team-a"`, "parent/periodic-&lt;1&gt;", "running", "1 running / 1 total"},
			absent:  []string{"parent/periodic-<1>", "most recent"},
		},
		{
			name: "bounded list says so",
			job: JobDetail{ID: "parent", Name: "parent", ChildJobs: ChildJobSummary{
				Applicable: true, LaunchesAvailable: true, LaunchesTotal: 75, Launches: []JobSummary{launch},
			}},
			present: []string{"Showing the 1 most recent of 75 child jobs"},
		},
		{
			name:    "no launches yet",
			job:     JobDetail{ID: "parent", Name: "parent", ChildJobs: ChildJobSummary{Applicable: true, LaunchesAvailable: true}},
			present: []string{"This job has not launched any child jobs."},
		},
		{
			name:    "launches unavailable",
			job:     JobDetail{ID: "parent", Name: "parent", ChildJobs: ChildJobSummary{Applicable: true}},
			present: []string{"Job launches are temporarily unavailable."},
		},
		{
			name:    "child links back to its parent",
			job:     JobDetail{ID: "parent/dispatch-1", Name: "parent/dispatch-1", ParentID: "par ent", Dispatched: true, Namespace: "team-a", Region: "west"},
			present: []string{"Parent Job", `href="/ui/jobs/par%20ent?namespace=team-a&amp;region=west"`},
			absent:  []string{"Job Launches"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			html := renderJobDetail(t, tt.job)
			for _, want := range tt.present {
				if !strings.Contains(html, want) {
					t.Errorf("rendered overview does not contain %q", want)
				}
			}
			for _, unwanted := range tt.absent {
				if strings.Contains(html, unwanted) {
					t.Errorf("rendered overview contains %q", unwanted)
				}
			}
		})
	}
}

func TestJobOverviewShowsChildJobsInPlaceOfAllocationsForParents(t *testing.T) {
	for _, test := range []struct {
		name           string
		job            JobDetail
		wantAllocation bool
		wantChildJobs  bool
	}{
		{
			name: "service job",
			job: JobDetail{ID: "web", Name: "web", Type: "service", Allocations: AllocationSummary{
				Available: true, Running: 2,
			}},
			wantAllocation: true,
		},
		{
			name: "periodic parent",
			job: JobDetail{ID: "nightly", Name: "nightly", Type: "batch", Periodic: true, Allocations: AllocationSummary{Available: true},
				ChildJobs: ChildJobSummary{Applicable: true, Available: true, Dead: 1}},
			wantChildJobs: true,
		},
		{
			name: "parameterized parent",
			job: JobDetail{ID: "dispatcher", Name: "dispatcher", Type: "batch", Parameterized: &ParameterizedJob{Payload: "optional"},
				Allocations: AllocationSummary{Available: true},
				ChildJobs:   ChildJobSummary{Applicable: true, Available: true, Running: 1}},
			wantChildJobs: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			html := renderJobDetail(t, test.job)
			if got := strings.Contains(html, "data-overview-allocation-summary"); got != test.wantAllocation {
				t.Errorf("allocation summary shown = %t, want %t", got, test.wantAllocation)
			}
			if got := strings.Contains(html, "data-overview-child-jobs"); got != test.wantChildJobs {
				t.Errorf("child jobs shown = %t, want %t", got, test.wantChildJobs)
			}
		})
	}
}

func TestJobRowCountsChildJobsForParents(t *testing.T) {
	for _, test := range []struct {
		name      string
		job       JobSummary
		want      []string
		forbidden []string
	}{
		{
			name:      "service job",
			job:       JobSummary{ID: "web", Name: "web", Allocations: AllocationSummary{Available: true, Running: 2, Starting: 1}},
			want:      []string{"2 running / 3 total", "1 pending · 0 complete · 0 unhealthy"},
			forbidden: []string{"child"},
		},
		{
			name: "periodic parent with one finished run",
			job: JobSummary{ID: "nightly", Name: "nightly", Allocations: AllocationSummary{Available: true},
				ChildJobs: ChildJobSummary{Applicable: true, Available: true, Dead: 1}},
			want:      []string{"0 running / 1 child", "0 pending · 1 dead"},
			forbidden: []string{"total", "unhealthy"},
		},
		{
			name: "parameterized parent with dispatched runs",
			job: JobSummary{ID: "dispatcher", Name: "dispatcher", Allocations: AllocationSummary{Available: true},
				ChildJobs: ChildJobSummary{Applicable: true, Available: true, Pending: 1, Running: 2, Dead: 3}},
			want:      []string{"2 running / 6 children", "1 pending · 3 dead"},
			forbidden: []string{"total", "unhealthy"},
		},
		{
			name:      "parent whose summary could not be read",
			job:       JobSummary{ID: "nightly", Name: "nightly", ChildJobs: ChildJobSummary{Applicable: true}},
			want:      []string{"Unavailable"},
			forbidden: []string{"children", "0 running"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			if err := jobRow(test.job).Render(context.Background(), &output); err != nil {
				t.Fatalf("render job row: %v", err)
			}
			html := output.String()
			for _, expected := range test.want {
				if !strings.Contains(html, expected) {
					t.Errorf("job row does not contain %q: %s", expected, html)
				}
			}
			for _, unexpected := range test.forbidden {
				if strings.Contains(html, unexpected) {
					t.Errorf("job row unexpectedly contains %q: %s", unexpected, html)
				}
			}
		})
	}
}
