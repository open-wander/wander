// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package drainer

import (
	"bytes"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/state"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"
)

// runLoops counts the goroutines that are inside NodeDrainer.run.
func runLoops(t *testing.T) int {
	t.Helper()
	var buf bytes.Buffer
	must.NoError(t, pprof.Lookup("goroutine").WriteTo(&buf, 2))
	return strings.Count(buf.String(), "drainer.(*NodeDrainer).run(")
}

// Not parallel: the count covers every drainer in the process.
func TestNodeDrainer_SetEnabled_RunLoopExits(t *testing.T) {
	d := NewNodeDrainer(&NodeDrainerConfig{
		Logger:                testlog.HCLogger(t),
		JobFactory:            GetDrainingJobWatcher,
		NodeFactory:           GetNodeWatcherFactory(),
		DrainDeadlineFactory:  GetDeadlineNotifier,
		StateQueriesPerSecond: LimitStateQueriesPerSecond,
		BatchUpdateInterval:   BatchUpdateInterval,
	})
	store := state.TestStateStore(t)

	waitForLoops := func(n int) {
		t.Helper()
		must.Wait(t, wait.InitialSuccess(
			wait.BoolFunc(func() bool { return runLoops(t) == n }),
			wait.Timeout(5*time.Second),
			wait.Gap(10*time.Millisecond),
		))
	}

	// Leadership can be asserted again without having been given up first
	d.SetEnabled(true, store)
	waitForLoops(1)
	d.SetEnabled(true, store)
	waitForLoops(1)

	d.SetEnabled(false, nil)
	waitForLoops(0)
}
