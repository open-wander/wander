// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package allocrunner

import (
	"strings"
	"testing"
	"time"

	"github.com/armon/go-metrics"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	arstate "github.com/open-wander/wander/client/allocrunner/state"
	"github.com/open-wander/wander/client/state"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"
)

// maxRunAlloc returns a batch allocation with a limit whose main task runs for
// runFor and which has a poststop task.
func maxRunAlloc(limit time.Duration, runFor string) *structs.Allocation {
	alloc := mock.BatchAlloc()
	tg := alloc.Job.TaskGroups[0]
	tg.MaxRunDuration = &limit

	main := tg.Tasks[0]
	main.Driver = "mock_driver"
	main.KillTimeout = 10 * time.Millisecond
	main.Config = map[string]any{"run_for": runFor}

	poststop := main.Copy()
	poststop.Name = "poststop"
	poststop.Config = map[string]any{"run_for": "1ms"}
	poststop.Lifecycle = &structs.TaskLifecycleConfig{Hook: structs.TaskLifecycleHookPoststop}
	tg.Tasks = append(tg.Tasks, poststop)

	alloc.AllocatedResources.Tasks[poststop.Name] = alloc.AllocatedResources.Tasks[main.Name]
	return alloc
}

func waitForStatus(t *testing.T, upd *MockStateUpdater, status string) *structs.Allocation {
	t.Helper()
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool {
			last := upd.Last()
			return last != nil && last.ClientStatus == status
		}),
		wait.Timeout(20*time.Second),
		wait.Gap(10*time.Millisecond),
	))
	return upd.Last()
}

func hasEvent(ts *structs.TaskState, eventType string) bool {
	for _, e := range ts.Events {
		if e.Type == eventType {
			return true
		}
	}
	return false
}

func TestAllocRunner_MaxRunDuration(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		limit    time.Duration
		runFor   string
		exitCode int
		jobType  string
		status   string
		desc     string
		poststop bool
	}{
		{
			name: "limit passes", limit: 500 * time.Millisecond, runFor: "1h", jobType: structs.JobTypeBatch,
			status: structs.AllocClientStatusComplete, desc: allocMaxRunExceeded,
		},
		{
			name: "sysbatch", limit: 500 * time.Millisecond, runFor: "1h", jobType: structs.JobTypeSysBatch,
			status: structs.AllocClientStatusComplete, desc: allocMaxRunExceeded,
		},
		{
			name: "ends before the limit", limit: time.Hour, runFor: "10ms", jobType: structs.JobTypeBatch,
			status: structs.AllocClientStatusComplete, desc: "All tasks have completed", poststop: true,
		},
		{
			name: "fails before the limit", limit: time.Hour, runFor: "10ms", exitCode: 1, jobType: structs.JobTypeBatch,
			status: structs.AllocClientStatusFailed, desc: "Failed tasks", poststop: true,
		},
		{
			name: "ignored in a service job", limit: time.Millisecond, runFor: "300ms", jobType: structs.JobTypeService,
			// A service task that exits with no restarts left has failed
			status: structs.AllocClientStatusFailed, desc: "Failed tasks", poststop: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			alloc := maxRunAlloc(tc.limit, tc.runFor)
			alloc.Job.Type = tc.jobType
			tg := alloc.Job.TaskGroups[0]
			for _, task := range tg.Tasks {
				task.RestartPolicy = &structs.RestartPolicy{Mode: structs.RestartPolicyModeFail}
			}
			tg.Tasks[0].Config["exit_code"] = tc.exitCode
			main := tg.Tasks[0].Name

			conf, cleanup := testAllocRunnerConfig(t, alloc)
			defer cleanup()
			ar, err := NewAllocRunner(conf)
			must.NoError(t, err)
			defer destroy(ar)
			go ar.Run()

			upd := conf.StateUpdater.(*MockStateUpdater)
			last := waitForStatus(t, upd, tc.status)
			must.Eq(t, tc.desc, last.ClientDescription)
			must.Eq(t, tc.desc, ar.AllocState().ClientDescription)
			must.Eq(t, tc.desc == allocMaxRunExceeded, hasEvent(last.TaskStates[main], structs.TaskMaxRunDurationExceeded))
			must.Eq(t, tc.status == structs.AllocClientStatusFailed, last.TaskStates[main].Failed)

			// The poststop task of a failed allocation ends after the failure
			// is reported
			must.Wait(t, wait.InitialSuccess(
				wait.BoolFunc(func() bool { return upd.Last().TaskStates["poststop"].State == structs.TaskStateDead }),
				wait.Timeout(20*time.Second),
				wait.Gap(10*time.Millisecond),
			))
			must.Eq(t, tc.poststop, !upd.Last().TaskStates["poststop"].StartedAt.IsZero())
		})
	}
}

// A task waiting to restart ends at the limit too, without failing the
// allocation, and its restarts do not start the time again.
func TestAllocRunner_MaxRunDuration_Restarts(t *testing.T) {
	ci.Parallel(t)

	alloc := maxRunAlloc(time.Second, "10ms")
	main := alloc.Job.TaskGroups[0].Tasks[0]
	main.Config["exit_code"] = 1
	main.RestartPolicy = &structs.RestartPolicy{
		Attempts: 1000, Interval: time.Hour, Delay: 50 * time.Millisecond, Mode: structs.RestartPolicyModeFail,
	}

	conf, cleanup := testAllocRunnerConfig(t, alloc)
	defer cleanup()
	ar, err := NewAllocRunner(conf)
	must.NoError(t, err)
	defer destroy(ar)
	go ar.Run()

	last := waitForStatus(t, conf.StateUpdater.(*MockStateUpdater), structs.AllocClientStatusComplete)
	must.Eq(t, allocMaxRunExceeded, last.ClientDescription)
	must.Positive(t, last.TaskStates[main.Name].Restarts)
}

// A restarted client counts from the stored start, and still knows why an
// allocation that ended before the restart did.
func TestAllocRunner_MaxRunDuration_Restore(t *testing.T) {
	ci.Parallel(t)

	alloc := maxRunAlloc(time.Hour, "1h")
	conf, cleanup := testAllocRunnerConfig(t, alloc)
	defer cleanup()
	conf.StateDB = state.NewMemDB(conf.Logger)
	must.NoError(t, conf.StateDB.PutMaxRun(alloc.ID, &arstate.MaxRun{StartedAt: time.Now().Add(-2 * time.Hour)}))

	ar, err := NewAllocRunner(conf)
	must.NoError(t, err)
	must.NoError(t, ar.Restore())
	defer destroy(ar)
	go ar.Run()
	last := waitForStatus(t, conf.StateUpdater.(*MockStateUpdater), structs.AllocClientStatusComplete)
	must.Eq(t, allocMaxRunExceeded, last.ClientDescription)

	again, err := NewAllocRunner(conf)
	must.NoError(t, err)
	must.NoError(t, again.Restore())
	must.Eq(t, allocMaxRunExceeded, again.AllocState().ClientDescription)
}

func TestMaxRunHook_Update(t *testing.T) {
	ci.Parallel(t)

	withLimit := func(alloc *structs.Allocation, limit *time.Duration) *interfaces.RunnerUpdateRequest {
		alloc = alloc.Copy()
		alloc.Job.TaskGroups[0].MaxRunDuration = limit
		return &interfaces.RunnerUpdateRequest{Alloc: alloc}
	}
	newHook := func(alloc *structs.Allocation) (*maxRunHook, state.StateDB, chan struct{}) {
		expired := make(chan struct{}, 10)
		db := state.NewMemDB(testlog.HCLogger(t))
		h := newMaxRunHook(maxRunHookConfig{
			alloc: alloc, stateDB: db, logger: testlog.HCLogger(t),
			expire: func() { expired <- struct{}{} },
		})
		t.Cleanup(h.Shutdown)
		return h, db, expired
	}
	mustExpire := func(t *testing.T, expired chan struct{}) {
		t.Helper()
		select {
		case <-expired:
		case <-time.After(10 * time.Second):
			t.Fatal("the limit did not end the allocation")
		}
	}
	mustNotExpire := func(t *testing.T, expired chan struct{}) {
		t.Helper()
		select {
		case <-expired:
			t.Fatal("the allocation was ended")
		case <-time.After(300 * time.Millisecond):
		}
	}

	t.Run("no limit stores nothing and a later one counts from the start", func(t *testing.T) {
		alloc := mock.BatchAlloc()
		h, db, expired := newHook(alloc)
		must.NoError(t, h.restore(time.Now().Add(-time.Minute)))
		must.NoError(t, h.Prerun())
		record, err := db.GetMaxRun(alloc.ID)
		must.NoError(t, err)
		must.Nil(t, record)

		must.NoError(t, h.Update(withLimit(alloc, new(30*time.Second))))
		mustExpire(t, expired)
		record, err = db.GetMaxRun(alloc.ID)
		must.NoError(t, err)
		must.NotNil(t, record)
	})

	t.Run("a longer limit or none replaces a short one", func(t *testing.T) {
		for _, limit := range []*time.Duration{nil, new(time.Hour)} {
			alloc := withLimit(mock.BatchAlloc(), new(200*time.Millisecond)).Alloc
			h, _, expired := newHook(alloc)
			must.NoError(t, h.Prerun())
			must.NoError(t, h.Update(withLimit(alloc, limit)))
			mustNotExpire(t, expired)
		}
	})

	t.Run("nothing ends after postrun", func(t *testing.T) {
		alloc := withLimit(mock.BatchAlloc(), new(100*time.Millisecond)).Alloc
		h, _, expired := newHook(alloc)
		must.NoError(t, h.Prerun())
		must.NoError(t, h.Postrun())
		must.NoError(t, h.Update(withLimit(alloc, new(time.Millisecond))))
		mustNotExpire(t, expired)
	})
}

// The gauges go to the metrics library the agent configures.
func TestMaxRunHook_PublishesMetrics(t *testing.T) {
	sink := metrics.NewInmemSink(time.Minute, time.Minute)
	cfg := metrics.DefaultConfig("test")
	cfg.EnableHostname = false
	cfg.EnableRuntimeMetrics = false
	_, err := metrics.NewGlobal(cfg, sink)
	must.NoError(t, err)

	alloc := mock.BatchAlloc()
	alloc.Job.TaskGroups[0].MaxRunDuration = new(time.Hour)
	hook := newMaxRunHook(maxRunHookConfig{
		alloc:           alloc,
		logger:          testlog.HCLogger(t),
		stateDB:         state.NewMemDB(testlog.HCLogger(t)),
		expire:          func() {},
		metricsInterval: 5 * time.Millisecond,
	})
	must.NoError(t, hook.Prerun())
	defer hook.Shutdown()

	must.Wait(t, wait.InitialSuccess(wait.Timeout(5*time.Second), wait.Gap(10*time.Millisecond), wait.BoolFunc(func() bool {
		for _, interval := range sink.Data() {
			interval.RLock()
			defer interval.RUnlock()
			for name, gauge := range interval.Gauges {
				if strings.Contains(name, "max_run_duration.configured_seconds") && gauge.Value == 3600 {
					return true
				}
			}
		}
		return false
	})))
}
