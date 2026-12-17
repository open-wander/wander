package handlers

import (
	"slices"
	"sync"
	"time"

	"github.com/open-wander/wander/ui/templates/partials/allocationspartials"
)

// The client agent keeps no usage history, so the UI agent remembers the
// samples it has already fetched for the allocation page. The limits keep the
// buffer small: an hour of samples at the page's polling rate, for a handful
// of allocations someone is actually looking at.
const (
	usageHistoryRetention    = time.Hour
	usageHistoryMinSpacing   = 2 * time.Second
	usageHistoryMaxSamples   = int(usageHistoryRetention / usageHistoryMinSpacing)
	usageHistoryMaxAllocs    = 32
	usageHistoryKeySeparator = "\x00"
)

// usageHistory holds recent resource samples per allocation. Samples are only
// added when someone views the allocation, so the history has gaps for the
// time nobody was watching. It is safe for concurrent use.
type usageHistory struct {
	mu         sync.Mutex
	now        func() time.Time
	retention  time.Duration
	minSpacing time.Duration
	maxSamples int
	maxAllocs  int
	allocs     map[string][]allocationspartials.UsagePoint
}

func newUsageHistory() *usageHistory {
	return &usageHistory{
		now:        time.Now,
		retention:  usageHistoryRetention,
		minSpacing: usageHistoryMinSpacing,
		maxSamples: usageHistoryMaxSamples,
		maxAllocs:  usageHistoryMaxAllocs,
		allocs:     make(map[string][]allocationspartials.UsagePoint),
	}
}

// usageHistoryKey scopes the buffer by region because allocation lookups are
// regional: a not-found answer from one region says nothing about another.
func usageHistoryKey(region, allocID string) string {
	return region + usageHistoryKeySeparator + allocID
}

// Record stores a sample taken now. The receive time on this agent is used
// rather than the client's timestamp so that retention is measured against a
// single clock. Samples closer together than the minimum spacing are skipped,
// which keeps the per-allocation cap covering the full retention window no
// matter how many browsers poll the same allocation.
func (h *usageHistory) Record(key string, cpuPercent float64, memoryBytes uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// Read the clock under the lock so that concurrent callers append in
	// time order, which pruning relies on.
	now := h.now()

	samples, ok := h.allocs[key]
	if !ok {
		h.makeRoomLocked(now)
	}
	samples = h.pruneLocked(samples, now)
	if n := len(samples); n > 0 && now.Sub(samples[n-1].At) < h.minSpacing {
		h.allocs[key] = samples
		return
	}
	if len(samples) >= h.maxSamples {
		samples = slices.Delete(samples, 0, len(samples)-h.maxSamples+1)
	}
	h.allocs[key] = append(samples, allocationspartials.UsagePoint{
		At:          now,
		CPUPercent:  cpuPercent,
		MemoryBytes: memoryBytes,
	})
}

// Samples returns a copy of the retained samples, oldest first.
func (h *usageHistory) Samples(key string) []allocationspartials.UsagePoint {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()

	samples, ok := h.allocs[key]
	if !ok {
		return nil
	}
	samples = h.pruneLocked(samples, now)
	if len(samples) == 0 {
		delete(h.allocs, key)
		return nil
	}
	h.allocs[key] = samples
	return slices.Clone(samples)
}

// Drop forgets an allocation, for example once it has been garbage-collected.
func (h *usageHistory) Drop(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.allocs, key)
}

// Len reports how many allocations are held.
func (h *usageHistory) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.allocs)
}

// pruneLocked removes samples older than the retention window. Samples are
// appended in time order, so the expired ones are always a prefix.
func (h *usageHistory) pruneLocked(samples []allocationspartials.UsagePoint, now time.Time) []allocationspartials.UsagePoint {
	cutoff := now.Add(-h.retention)
	keep, _ := slices.BinarySearchFunc(samples, cutoff, func(sample allocationspartials.UsagePoint, cutoff time.Time) int {
		if sample.At.Before(cutoff) {
			return -1
		}
		return 1
	})
	if keep == 0 {
		return samples
	}
	return slices.Delete(samples, 0, keep)
}

// makeRoomLocked frees a slot for a new allocation. Allocations whose newest
// sample has expired go first, which also clears out allocations that were
// garbage-collected while nobody was looking; after that the allocation
// watched least recently is evicted.
func (h *usageHistory) makeRoomLocked(now time.Time) {
	if len(h.allocs) < h.maxAllocs {
		return
	}
	cutoff := now.Add(-h.retention)
	oldestKey := ""
	var oldest time.Time
	for key, samples := range h.allocs {
		if len(samples) == 0 || samples[len(samples)-1].At.Before(cutoff) {
			delete(h.allocs, key)
			continue
		}
		last := samples[len(samples)-1].At
		if oldestKey == "" || last.Before(oldest) {
			oldestKey, oldest = key, last
		}
	}
	if len(h.allocs) >= h.maxAllocs && oldestKey != "" {
		delete(h.allocs, oldestKey)
	}
}
