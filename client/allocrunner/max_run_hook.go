// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package allocrunner

import (
	"context"
	"sync"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-metrics"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	arstate "github.com/open-wander/wander/client/allocrunner/state"
	"github.com/open-wander/wander/client/state"
	"github.com/open-wander/wander/nomad/structs"
)

var (
	_ interfaces.RunnerPrerunHook  = (*maxRunHook)(nil)
	_ interfaces.RunnerUpdateHook  = (*maxRunHook)(nil)
	_ interfaces.RunnerPostrunHook = (*maxRunHook)(nil)
	_ interfaces.ShutdownHook      = (*maxRunHook)(nil)
)

// maxRunHookConfig holds what a maxRunHook needs from its allocation runner.
type maxRunHookConfig struct {
	alloc   *structs.Allocation
	stateDB state.StateDB
	logger  hclog.Logger

	// expire ends the allocation. It is called once the limit has passed.
	expire func()

	// metricsInterval is how often the limit is published, or zero for never.
	metricsInterval time.Duration
}

// maxRunHook ends an allocation that has run for its group's max_run_duration.
// The time counts from when this client first ran the allocation, so image and
// artifact downloads count, and restarts of tasks or of the client agent do not
// start it again.
type maxRunHook struct {
	maxRunHookConfig

	mu sync.Mutex

	// record is what survives a client restart. It is only stored once the
	// group has a limit, which saves a write for every other allocation.
	record *arstate.MaxRun
	stored bool

	limit    time.Duration
	stopWait context.CancelFunc
	finished bool
}

func newMaxRunHook(cfg maxRunHookConfig) *maxRunHook {
	h := &maxRunHook{maxRunHookConfig: cfg, record: &arstate.MaxRun{}}
	h.logger = cfg.logger.Named(h.Name())
	return h
}

// Name implements interfaces.RunnerHook.
func (h *maxRunHook) Name() string { return "max_run_duration" }

// restore loads the stored record. An allocation that had no limit before the
// client restarted has none, so its time counts from its first task start.
func (h *maxRunHook) restore(firstTaskStart time.Time) error {
	record, err := h.stateDB.GetMaxRun(h.alloc.ID)
	if err != nil {
		return err
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if record != nil {
		h.record, h.stored = record, true
	} else {
		h.record.StartedAt = firstTaskStart
	}
	return nil
}

// Prerun implements interfaces.RunnerPrerunHook.
func (h *maxRunHook) Prerun() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.record.StartedAt.IsZero() {
		h.record.StartedAt = time.Now()
	}
	h.watchLocked(h.alloc)
	return nil
}

// Update implements interfaces.RunnerUpdateHook. The new limit counts from the
// same start.
func (h *maxRunHook) Update(req *interfaces.RunnerUpdateRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	// An update can arrive before Prerun, which then starts the watch
	h.alloc = req.Alloc
	if !h.record.StartedAt.IsZero() {
		h.watchLocked(req.Alloc)
	}
	return nil
}

// Postrun implements interfaces.RunnerPostrunHook.
func (h *maxRunHook) Postrun() error {
	h.finish()
	return nil
}

// Shutdown implements interfaces.ShutdownHook.
func (h *maxRunHook) Shutdown() { h.finish() }

func (h *maxRunHook) finish() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.finished = true
	h.stopLocked()
}

func (h *maxRunHook) stopLocked() {
	if h.stopWait != nil {
		h.stopWait()
		h.stopWait = nil
	}
}

// watchLocked waits for the limit alloc's group sets, in place of any earlier
// one. The caller holds the lock.
func (h *maxRunHook) watchLocked(alloc *structs.Allocation) {
	var limit time.Duration
	if tg := alloc.Job.LookupTaskGroup(alloc.TaskGroup); tg != nil {
		limit = tg.MaxRunLimit(alloc.Job.Type)
	}
	if h.finished || limit == h.limit {
		return
	}
	h.limit = limit
	h.stopLocked()
	if limit == 0 {
		return
	}

	if !h.stored {
		h.storeLocked()
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.stopWait = cancel
	go h.wait(ctx, alloc, h.record.StartedAt.Add(limit), limit)
}

// storeLocked writes the record. A failed write costs accuracy after a client
// restart only, so the allocation runs on. The caller holds the lock.
func (h *maxRunHook) storeLocked() {
	if err := h.stateDB.PutMaxRun(h.alloc.ID, h.record.Copy()); err != nil {
		h.logger.Warn("failed to store the start of the allocation", "error", err)
		return
	}
	h.stored = true
}

// wait publishes the limit until it passes and then ends the allocation.
func (h *maxRunHook) wait(ctx context.Context, alloc *structs.Allocation, deadline time.Time, limit time.Duration) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()

	var publish <-chan time.Time
	if h.metricsInterval > 0 {
		ticker := time.NewTicker(h.metricsInterval)
		defer ticker.Stop()
		publish = ticker.C
	}

	labels := []metrics.Label{
		{Name: "job", Value: alloc.Job.Name},
		{Name: "task_group", Value: alloc.TaskGroup},
		{Name: "alloc_id", Value: alloc.ID},
		{Name: "namespace", Value: alloc.Namespace},
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-publish:
			metrics.SetGaugeWithLabels([]string{"client", "allocs", "max_run_duration", "configured_seconds"},
				float32(limit.Seconds()), labels)
			metrics.SetGaugeWithLabels([]string{"client", "allocs", "max_run_duration", "remaining_seconds"},
				float32(max(0, time.Until(deadline).Seconds())), labels)
		case <-timer.C:
			// An update may have replaced the limit as it passed
			if ctx.Err() == nil {
				h.logger.Info("allocation exceeded max_run_duration", "max_run_duration", limit)
				h.expire()
			}
			return
		}
	}
}

// markExceeded records that the limit ended the allocation.
func (h *maxRunHook) markExceeded() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.record.Exceeded = true
	h.storeLocked()
}

// exceeded reports whether the limit ended the allocation.
func (h *maxRunHook) exceeded() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.record.Exceeded
}
