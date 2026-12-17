package handlers

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// fakeUsageClock is a manually advanced clock for the usage buffer.
type fakeUsageClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeUsageClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeUsageClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// useFakeUsageClock replaces the buffer's clock with one the test advances.
func useFakeUsageClock(history *usageHistory) *fakeUsageClock {
	clock := &fakeUsageClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	history.now = clock.Now
	return clock
}

func newTestUsageHistory(maxSamples, maxAllocs int) (*usageHistory, *fakeUsageClock) {
	history := newUsageHistory()
	clock := useFakeUsageClock(history)
	history.maxSamples = maxSamples
	history.maxAllocs = maxAllocs
	return history, clock
}

func TestUsageHistoryRecord(t *testing.T) {
	type step struct {
		advance time.Duration
		key     string
		cpu     float64
	}
	cases := []struct {
		name       string
		maxSamples int
		maxAllocs  int
		steps      []step
		want       map[string][]float64
	}{
		{
			name:       "keeps samples oldest first",
			maxSamples: 10, maxAllocs: 4,
			steps: []step{{0, "a", 1}, {3 * time.Second, "a", 2}, {3 * time.Second, "a", 3}},
			want:  map[string][]float64{"a": {1, 2, 3}},
		},
		{
			name:       "skips samples closer than the minimum spacing",
			maxSamples: 10, maxAllocs: 4,
			steps: []step{{0, "a", 1}, {time.Second, "a", 2}, {2 * time.Second, "a", 3}},
			want:  map[string][]float64{"a": {1, 3}},
		},
		{
			name:       "caps samples per allocation by dropping the oldest",
			maxSamples: 3, maxAllocs: 4,
			steps: []step{{0, "a", 1}, {3 * time.Second, "a", 2}, {3 * time.Second, "a", 3}, {3 * time.Second, "a", 4}, {3 * time.Second, "a", 5}},
			want:  map[string][]float64{"a": {3, 4, 5}},
		},
		{
			name:       "drops samples older than the retention window",
			maxSamples: 10, maxAllocs: 4,
			steps: []step{{0, "a", 1}, {30 * time.Minute, "a", 2}, {31 * time.Minute, "a", 3}},
			want:  map[string][]float64{"a": {2, 3}},
		},
		{
			name:       "evicts the allocation watched least recently",
			maxSamples: 10, maxAllocs: 2,
			steps: []step{{0, "a", 1}, {3 * time.Second, "b", 2}, {3 * time.Second, "a", 3}, {3 * time.Second, "c", 4}},
			want:  map[string][]float64{"a": {1, 3}, "b": nil, "c": {4}},
		},
		{
			name:       "evicts expired allocations before live ones",
			maxSamples: 10, maxAllocs: 2,
			steps: []step{{0, "old", 1}, {59 * time.Minute, "live", 2}, {2 * time.Minute, "new", 3}},
			want:  map[string][]float64{"old": nil, "live": {2}, "new": {3}},
		},
		{
			name:       "keeps allocations apart",
			maxSamples: 10, maxAllocs: 4,
			steps: []step{{0, "a", 1}, {0, "b", 2}},
			want:  map[string][]float64{"a": {1}, "b": {2}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			history, clock := newTestUsageHistory(tc.maxSamples, tc.maxAllocs)
			for _, s := range tc.steps {
				clock.Advance(s.advance)
				history.Record(s.key, s.cpu, uint64(s.cpu)*1024)
			}
			if history.Len() > tc.maxAllocs {
				t.Fatalf("held %d allocations, cap is %d", history.Len(), tc.maxAllocs)
			}
			for key, want := range tc.want {
				samples := history.Samples(key)
				got := make([]float64, 0, len(samples))
				for i, sample := range samples {
					got = append(got, sample.CPUPercent)
					if sample.MemoryBytes != uint64(sample.CPUPercent)*1024 {
						t.Errorf("%s[%d] memory = %d, want %d", key, i, sample.MemoryBytes, uint64(sample.CPUPercent)*1024)
					}
					if i > 0 && !samples[i-1].At.Before(sample.At) {
						t.Errorf("%s samples out of order at %d: %v then %v", key, i, samples[i-1].At, sample.At)
					}
				}
				if fmt.Sprint(got) != fmt.Sprint(append([]float64{}, want...)) {
					t.Errorf("%s samples = %v, want %v", key, got, want)
				}
			}
		})
	}
}

func TestUsageHistoryDropAndCopy(t *testing.T) {
	history, _ := newTestUsageHistory(10, 4)
	history.Record("a", 1, 1)
	history.Record("b", 2, 2)

	samples := history.Samples("a")
	samples[0].CPUPercent = 99
	if got := history.Samples("a")[0].CPUPercent; got != 1 {
		t.Fatalf("caller changed the buffer through the returned slice: %v", got)
	}

	history.Drop("a")
	if got := history.Samples("a"); got != nil {
		t.Fatalf("dropped allocation still has samples: %v", got)
	}
	if history.Len() != 1 || len(history.Samples("b")) != 1 {
		t.Fatalf("drop removed another allocation")
	}
}

func TestUsageHistorySamplesForgetsExpiredAllocation(t *testing.T) {
	history, clock := newTestUsageHistory(10, 4)
	history.Record("a", 1, 1)
	clock.Advance(usageHistoryRetention + time.Second)
	if got := history.Samples("a"); got != nil {
		t.Fatalf("expired samples returned: %v", got)
	}
	if history.Len() != 0 {
		t.Fatalf("expired allocation still held")
	}
}

func TestUsageHistoryKeyScopesByRegion(t *testing.T) {
	if usageHistoryKey("west", "alloc-1") == usageHistoryKey("east", "alloc-1") {
		t.Fatal("same allocation ID in two regions shares a buffer")
	}
}

func TestUsageHistoryConcurrentUse(t *testing.T) {
	history := newUsageHistory()
	history.minSpacing = 0
	history.maxSamples = 50
	history.maxAllocs = 8

	var wg sync.WaitGroup
	for worker := range 16 {
		wg.Go(func() {
			for i := range 500 {
				key := fmt.Sprintf("alloc-%d", (worker+i)%12)
				history.Record(key, float64(i), uint64(i))
				_ = history.Samples(key)
				if i%97 == 0 {
					history.Drop(key)
				}
			}
		})
	}
	wg.Wait()

	if got := history.Len(); got > history.maxAllocs {
		t.Fatalf("held %d allocations, cap is %d", got, history.maxAllocs)
	}
	for worker := range 12 {
		samples := history.Samples(fmt.Sprintf("alloc-%d", worker))
		if len(samples) > history.maxSamples {
			t.Fatalf("held %d samples, cap is %d", len(samples), history.maxSamples)
		}
		for i := 1; i < len(samples); i++ {
			if samples[i].At.Before(samples[i-1].At) {
				t.Fatalf("samples out of order after concurrent use")
			}
		}
	}
}
