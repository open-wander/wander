package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// usageHistoryBackend serves one running allocation in region west, or the
// given status for the allocation lookup when infoStatus is set.
func usageHistoryBackend(t *testing.T, infoStatus *int, statsReads *int) *httptest.Server {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/allocation/alloc-1":
			if *infoStatus != http.StatusOK {
				http.Error(w, http.StatusText(*infoStatus), *infoStatus)
				return
			}
			writeJSON(t, w, json.RawMessage(`{
				"ID":"alloc-1","Namespace":"team-a","ClientStatus":"running",
				"AllocatedResources":{"Tasks":{"app":{"Cpu":{"CpuShares":50},"Memory":{"MemoryMB":32}}}},
				"TaskStates":{"app":{"State":"running"}}
			}`))
		case "/v1/client/allocation/alloc-1/stats":
			*statsReads++
			writeJSON(t, w, json.RawMessage(`{"ResourceUsage":{"CpuStats":{"Percent":40},"MemoryStats":{"RSS":8388608}},"Timestamp":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	return backend
}

// pollStatsPanel fetches a live statistics panel the way htmx polls it.
func pollStatsPanel(handler http.Handler, target string) *httptest.ResponseRecorder {
	request := requestWithToken(http.MethodGet, target)
	request.Header.Set(HXRequest, "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func pollAllocationStats(t *testing.T, handler *AllocationsHandler, region string) *httptest.ResponseRecorder {
	t.Helper()
	return pollStatsPanel(handler, "/ui/allocations/alloc-1/stats?namespace=team-a&region="+region)
}

func TestAllocationStatsPollBuildsUsageHistory(t *testing.T) {
	status, statsReads := http.StatusOK, 0
	backend := usageHistoryBackend(t, &status, &statsReads)
	handler := NewAllocationsHandler(newJobsTestHandler(t, backend.URL))
	clock := useFakeUsageClock(handler.usage)

	first := pollAllocationStats(t, handler, "west")
	if first.Code != http.StatusOK {
		t.Fatalf("first poll status = %d: %s", first.Code, first.Body.String())
	}
	assertContainsAll(t, first.Body.String(),
		`data-testid="allocation-usage-history"`, "Usage over time",
		"since this Wander agent started watching the allocation",
		"The chart appears once a few samples have been collected.",
	)

	clock.Advance(3 * time.Second)
	second := pollAllocationStats(t, handler, "west").Body.String()
	assertContainsAll(t, second,
		`data-usage-chart="cpu"`, `data-usage-chart="memory"`, "<polyline",
		"latest 40.0%, peak 40.0%",
		// The driver reported only RSS, so memory falls back to it.
		"latest 8.0 MiB, peak 8.0 MiB",
		"03:04:05", "03:04:08",
	)
	if strings.Contains(second, "The chart appears once") {
		t.Fatalf("history with two samples still shows the empty state")
	}
	if statsReads != 2 {
		t.Fatalf("stats reads = %d, want 2", statsReads)
	}
	if got := len(handler.usage.Samples(usageHistoryKey("west", "alloc-1"))); got != 2 {
		t.Fatalf("buffered samples = %d, want 2", got)
	}
}

func TestAllocationUsageHistoryLifecycle(t *testing.T) {
	cases := []struct {
		name        string
		region      string
		infoStatus  int
		wantKept    bool
		wantHistory bool
	}{
		{name: "allocation still exists", region: "west", infoStatus: http.StatusOK, wantKept: true, wantHistory: true},
		{name: "garbage-collected allocation is dropped", region: "west", infoStatus: http.StatusNotFound, wantKept: false},
		{name: "denied request neither reads nor drops", region: "west", infoStatus: http.StatusForbidden, wantKept: true},
		{name: "not found in another region keeps this region", region: "east", infoStatus: http.StatusNotFound, wantKept: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, statsReads := http.StatusOK, 0
			backend := usageHistoryBackend(t, &status, &statsReads)
			handler := NewAllocationsHandler(newJobsTestHandler(t, backend.URL))
			clock := useFakeUsageClock(handler.usage)
			key := usageHistoryKey("west", "alloc-1")
			handler.usage.Record(key, 99, 1024)
			clock.Advance(3 * time.Second)

			status = tc.infoStatus
			response := pollAllocationStats(t, handler, tc.region)
			body := response.Body.String()

			if kept := handler.usage.Samples(key) != nil; kept != tc.wantKept {
				t.Fatalf("history kept = %v, want %v", kept, tc.wantKept)
			}
			if shown := strings.Contains(body, "peak 99.0%"); shown != tc.wantHistory {
				t.Fatalf("remembered sample shown = %v, want %v: %s", shown, tc.wantHistory, body)
			}
			if tc.infoStatus != http.StatusOK && statsReads != 0 {
				t.Fatalf("stats read after the allocation lookup failed")
			}
		})
	}
}
