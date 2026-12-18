package handlers

import (
	"slices"
	"sync"
	"time"

	"github.com/open-wander/wander/ui/templates/components"
)

// Client agents keep no usage history, so the UI agent remembers the samples
// it has already fetched for the allocation and client pages. The limits keep
// each buffer small: an hour of samples at the pages' polling rate, for a
// handful of allocations or clients someone is actually looking at.
const (
	usageHistoryRetention    = time.Hour
	usageHistoryMinSpacing   = 2 * time.Second
	usageHistoryMaxSamples   = int(usageHistoryRetention / usageHistoryMinSpacing)
	usageHistoryMaxKeys      = 32
	usageHistoryKeySeparator = "\x00"
)

// usageHistory holds recent resource samples per watched object, such as an
// allocation or a client. Samples are only added when someone views the
// object, so the history has gaps for the time nobody was watching. Each page
// owns its own instance, so allocations and clients never compete for the
// same slots. It is safe for concurrent use.
type usageHistory struct {
	mu         sync.Mutex
	now        func() time.Time
	retention  time.Duration
	minSpacing time.Duration
	maxSamples int
	maxKeys    int
	series     map[string][]components.UsagePoint
}

func newUsageHistory() *usageHistory {
	return &usageHistory{
		now:        time.Now,
		retention:  usageHistoryRetention,
		minSpacing: usageHistoryMinSpacing,
		maxSamples: usageHistoryMaxSamples,
		maxKeys:    usageHistoryMaxKeys,
		series:     make(map[string][]components.UsagePoint),
	}
}

// usageHistoryKey scopes the buffer by region because allocation and node
// lookups are regional: a not-found answer from one region says nothing about
// another.
func usageHistoryKey(region, id string) string {
	return region + usageHistoryKeySeparator + id
}

// Record stores a sample taken now. The receive time on this agent is used
// rather than the client's timestamp so that retention is measured against a
// single clock. Samples closer together than the minimum spacing are skipped,
// which keeps the per-key cap covering the full retention window no matter
// how many browsers poll the same object.
func (h *usageHistory) Record(key string, cpuPercent float64, memoryBytes uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// Read the clock under the lock so that concurrent callers append in
	// time order, which pruning relies on.
	now := h.now()

	samples, ok := h.series[key]
	if !ok {
		h.makeRoomLocked(now)
	}
	samples = h.pruneLocked(samples, now)
	if n := len(samples); n > 0 && now.Sub(samples[n-1].At) < h.minSpacing {
		h.series[key] = samples
		return
	}
	if len(samples) >= h.maxSamples {
		samples = slices.Delete(samples, 0, len(samples)-h.maxSamples+1)
	}
	h.series[key] = append(samples, components.UsagePoint{
		At:          now,
		CPUPercent:  cpuPercent,
		MemoryBytes: memoryBytes,
	})
}

// Samples returns a copy of the retained samples, oldest first.
func (h *usageHistory) Samples(key string) []components.UsagePoint {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()

	samples, ok := h.series[key]
	if !ok {
		return nil
	}
	samples = h.pruneLocked(samples, now)
	if len(samples) == 0 {
		delete(h.series, key)
		return nil
	}
	h.series[key] = samples
	return slices.Clone(samples)
}

// Drop forgets a key, for example once its allocation or node has been
// garbage-collected.
func (h *usageHistory) Drop(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.series, key)
}

// Len reports how many keys are held.
func (h *usageHistory) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.series)
}

// pruneLocked removes samples older than the retention window. Samples are
// appended in time order, so the expired ones are always a prefix.
func (h *usageHistory) pruneLocked(samples []components.UsagePoint, now time.Time) []components.UsagePoint {
	cutoff := now.Add(-h.retention)
	keep, _ := slices.BinarySearchFunc(samples, cutoff, func(sample components.UsagePoint, cutoff time.Time) int {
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

// makeRoomLocked frees a slot for a new key. Keys whose newest sample has
// expired go first, which also clears out objects that were garbage-collected
// while nobody was looking; after that the key watched least recently is
// evicted.
func (h *usageHistory) makeRoomLocked(now time.Time) {
	if len(h.series) < h.maxKeys {
		return
	}
	cutoff := now.Add(-h.retention)
	oldestKey := ""
	var oldest time.Time
	for key, samples := range h.series {
		if len(samples) == 0 || samples[len(samples)-1].At.Before(cutoff) {
			delete(h.series, key)
			continue
		}
		last := samples[len(samples)-1].At
		if oldestKey == "" || last.Before(oldest) {
			oldestKey, oldest = key, last
		}
	}
	if len(h.series) >= h.maxKeys && oldestKey != "" {
		delete(h.series, oldestKey)
	}
}
