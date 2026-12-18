package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-wander/wander/api"
)

// clientUsageBackend serves node-1 in region west. The node lookup answers
// with nodeStatus, and the host statistics read with statsStatus; both are
// read on every request so that a test can change them between polls.
type clientUsageBackend struct {
	*httptest.Server
	nodeStatus  atomic.Int64
	statsStatus atomic.Int64
	statsReads  atomic.Int64
}

func newClientUsageBackend(t *testing.T) *clientUsageBackend {
	t.Helper()
	backend := &clientUsageBackend{}
	backend.nodeStatus.Store(http.StatusOK)
	backend.statsStatus.Store(http.StatusOK)
	backend.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/node/node-1":
			if status := int(backend.nodeStatus.Load()); status != http.StatusOK {
				http.Error(w, http.StatusText(status), status)
				return
			}
			writeJSON(t, w, &api.Node{ID: "node-1", Name: "worker-1", Status: api.NodeStatusReady, SchedulingEligibility: api.NodeSchedulingEligible})
		case "/v1/client/stats":
			backend.statsReads.Add(1)
			if status := int(backend.statsStatus.Load()); status != http.StatusOK {
				http.Error(w, http.StatusText(status), status)
				return
			}
			writeJSON(t, w, clientDetailStatsFixture())
		default:
			// The detail page also reads allocations and metadata; an empty
			// answer is enough for these tests.
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	return backend
}

func pollClientStats(t *testing.T, handler *ClientsHandler, region string) *httptest.ResponseRecorder {
	t.Helper()
	return pollStatsPanel(handler, "/ui/clients/node-1/stats?region="+region)
}

func TestClientStatsPollBuildsUsageHistory(t *testing.T) {
	backend := newClientUsageBackend(t)
	handler := NewClientsHandler(newJobsTestHandler(t, backend.URL))
	clock := useFakeUsageClock(handler.usage)

	first := pollClientStats(t, handler, "west")
	if first.Code != http.StatusOK {
		t.Fatalf("first poll status = %d: %s", first.Code, first.Body.String())
	}
	assertContainsAll(t, first.Body.String(),
		`id="client-live-stats"`, `hx-trigger="every 3s"`,
		`hx-get="/ui/clients/node-1/stats?region=west"`,
		"Current Host Statistics", "40.0%", "3.0 GiB",
		`data-testid="client-usage-history"`, "Usage over time",
		"since this Wander agent started watching the client",
		"The chart appears once a few samples have been collected.",
	)
	if strings.Contains(strings.ToLower(first.Body.String()), "<!doctype html") {
		t.Fatal("stats poll returned a full document")
	}

	clock.Advance(3 * time.Second)
	second := pollClientStats(t, handler, "west").Body.String()
	assertContainsAll(t, second,
		`data-usage-chart="cpu"`, `data-usage-chart="memory"`, "<polyline",
		// The fixture's cores are 50% and 30% busy.
		"latest 40.0%, peak 40.0%",
		"latest 3.0 GiB, peak 3.0 GiB",
		"03:04:05", "03:04:08",
	)
	if strings.Contains(second, "The chart appears once") {
		t.Fatal("history with two samples still shows the empty state")
	}
	if got := backend.statsReads.Load(); got != 2 {
		t.Fatalf("stats reads = %d, want 2", got)
	}
	if got := len(handler.usage.Samples(usageHistoryKey("west", "node-1"))); got != 2 {
		t.Fatalf("buffered samples = %d, want 2", got)
	}
}

func TestClientUsageHistoryLifecycle(t *testing.T) {
	cases := []struct {
		name        string
		region      string
		nodeStatus  int
		statsStatus int
		wantCode    int
		wantKept    bool
		wantHistory bool
		wantSamples int
		wantReads   int64
	}{
		{name: "node still exists", region: "west", nodeStatus: http.StatusOK, statsStatus: http.StatusOK, wantCode: http.StatusOK, wantKept: true, wantHistory: true, wantSamples: 2, wantReads: 1},
		{name: "garbage-collected node is dropped", region: "west", nodeStatus: http.StatusNotFound, statsStatus: http.StatusOK, wantCode: http.StatusNotFound},
		{name: "denied request neither reads nor drops", region: "west", nodeStatus: http.StatusForbidden, statsStatus: http.StatusOK, wantCode: http.StatusForbidden, wantKept: true, wantSamples: 1},
		{name: "not found in another region keeps this region", region: "east", nodeStatus: http.StatusNotFound, statsStatus: http.StatusOK, wantCode: http.StatusNotFound, wantKept: true, wantSamples: 1},
		{name: "unreachable client keeps history without a new sample", region: "west", nodeStatus: http.StatusOK, statsStatus: http.StatusServiceUnavailable, wantCode: http.StatusOK, wantKept: true, wantSamples: 1, wantReads: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := newClientUsageBackend(t)
			handler := NewClientsHandler(newJobsTestHandler(t, backend.URL))
			clock := useFakeUsageClock(handler.usage)
			key := usageHistoryKey("west", "node-1")
			handler.usage.Record(key, 99, 1024)
			clock.Advance(3 * time.Second)

			backend.nodeStatus.Store(int64(tc.nodeStatus))
			backend.statsStatus.Store(int64(tc.statsStatus))
			response := pollClientStats(t, handler, tc.region)
			body := response.Body.String()

			if response.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", response.Code, tc.wantCode, body)
			}
			samples := handler.usage.Samples(key)
			if kept := samples != nil; kept != tc.wantKept {
				t.Fatalf("history kept = %v, want %v", kept, tc.wantKept)
			}
			if len(samples) != tc.wantSamples {
				t.Fatalf("samples = %d, want %d", len(samples), tc.wantSamples)
			}
			if shown := strings.Contains(body, "peak 99.0%"); shown != tc.wantHistory {
				t.Fatalf("remembered sample shown = %v, want %v: %s", shown, tc.wantHistory, body)
			}
			if got := backend.statsReads.Load(); got != tc.wantReads {
				t.Fatalf("stats reads = %d, want %d", got, tc.wantReads)
			}
		})
	}
}

func TestClientStatsRouteGuards(t *testing.T) {
	deniedPermissions := NewUserPermissions(&ACLTokenInfo{
		Token:      &api.ACLToken{Type: "client"},
		IsValid:    true,
		ACLEnabled: true,
	})
	cases := []struct {
		name     string
		method   string
		htmx     bool
		perms    *UserPermissions
		wantCode int
	}{
		{name: "full page load is not a route", method: http.MethodGet, wantCode: http.StatusNotFound},
		{name: "writes are rejected", method: http.MethodPost, htmx: true, wantCode: http.StatusMethodNotAllowed},
		{name: "token without node read is refused", method: http.MethodGet, htmx: true, perms: deniedPermissions, wantCode: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := newClientUsageBackend(t)
			handler := NewClientsHandler(newJobsTestHandler(t, backend.URL))
			key := usageHistoryKey("west", "node-1")
			handler.usage.Record(key, 99, 1024)

			request := requestWithToken(tc.method, "/ui/clients/node-1/stats?region=west")
			if tc.htmx {
				request.Header.Set(HXRequest, "true")
			}
			if tc.perms != nil {
				request = request.WithContext(WithPermissions(request.Context(), tc.perms))
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", response.Code, tc.wantCode, response.Body.String())
			}
			if strings.Contains(response.Body.String(), "peak 99.0%") {
				t.Fatal("refused request shows remembered samples")
			}
			if got := backend.statsReads.Load(); got != 0 {
				t.Fatalf("stats reads = %d, want 0", got)
			}
		})
	}
}

func TestClientDetailRecordsAndShowsUsageHistory(t *testing.T) {
	backend := newClientUsageBackend(t)
	handler := NewClientsHandler(newJobsTestHandler(t, backend.URL))
	useFakeUsageClock(handler.usage)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, requestWithToken(http.MethodGet, "/ui/clients/node-1?region=west"))
	if response.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", response.Code, response.Body.String())
	}
	assertContainsAll(t, response.Body.String(),
		`id="client-live-stats"`, `hx-trigger="every 3s"`, "Updates every 3 seconds",
		`data-testid="client-usage-history"`, "since this Wander agent started watching the client",
	)
	if got := len(handler.usage.Samples(usageHistoryKey("west", "node-1"))); got != 1 {
		t.Fatalf("buffered samples after detail view = %d, want 1", got)
	}
}

func TestClientUsageHistoryConcurrentPolls(t *testing.T) {
	backend := newClientUsageBackend(t)
	handler := NewClientsHandler(newJobsTestHandler(t, backend.URL))
	handler.usage.minSpacing = 0

	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for range 10 {
				region := "west"
				if worker%2 == 1 {
					region = "east"
				}
				if response := pollClientStats(t, handler, region); response.Code != http.StatusOK {
					t.Errorf("poll status = %d", response.Code)
					return
				}
			}
		})
	}
	wg.Wait()

	if got := handler.usage.Len(); got != 2 {
		t.Fatalf("held %d keys, want one per region", got)
	}
	for _, region := range []string{"west", "east"} {
		samples := handler.usage.Samples(usageHistoryKey(region, "node-1"))
		if len(samples) != 40 {
			t.Fatalf("%s samples = %d, want 40", region, len(samples))
		}
		for i := 1; i < len(samples); i++ {
			if samples[i].At.Before(samples[i-1].At) {
				t.Fatalf("%s samples out of order after concurrent polls", region)
			}
		}
	}
}
