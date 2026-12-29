// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"

	"github.com/open-wander/wander/ci"
)

// TestController_ForwardsStderr covers what an operator sees when a controller
// writes to stderr: its own lines, under its configured name, capped and
// bounded.
func TestController_ForwardsStderr(t *testing.T) {
	ci.Parallel(t)

	var (
		mu  sync.Mutex
		buf bytes.Buffer
	)
	logger := hclog.New(&hclog.LoggerOptions{
		Output: &lockedWriter{mu: &mu, buf: &buf},
		Level:  hclog.Debug,
	})

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "noisy", "controller", sum, testPluginSpec{
		Stderr:       "a line the controller wrote",
		StderrRepeat: 3,
	})
	m, err := NewManager(ManagerConfig{
		Logger:    logger,
		Admission: testAdmissionConfig(t, pluginDir, ccfg),
		DataDir:   testDataDir(t),
	})
	must.NoError(t, err)
	t.Cleanup(m.Shutdown)
	must.NoError(t, m.Start())

	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return strings.Contains(buf.String(), "a line the controller wrote")
		}),
		wait.Timeout(10*time.Second),
		wait.Gap(50*time.Millisecond),
	))

	mu.Lock()
	defer mu.Unlock()
	must.StrContains(t, buf.String(), "admission.noisy:")
}

// TestController_StderrIsBounded checks that a controller writing without stop
// cannot fill the server's log, and that one enormous line is cut rather than
// written whole.
func TestController_StderrIsBounded(t *testing.T) {
	ci.Parallel(t)

	var (
		mu  sync.Mutex
		buf bytes.Buffer
	)
	logger := hclog.New(&hclog.LoggerOptions{
		Output: &lockedWriter{mu: &mu, buf: &buf},
		Level:  hclog.Debug,
	})

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "loud", "controller", sum, testPluginSpec{
		Stderr:       strings.Repeat("x", 8*maxLogMessage),
		StderrRepeat: 200,
	})
	m, err := NewManager(ManagerConfig{
		Logger:    logger,
		Admission: testAdmissionConfig(t, pluginDir, ccfg),
		DataDir:   testDataDir(t),
	})
	must.NoError(t, err)
	t.Cleanup(m.Shutdown)
	must.NoError(t, m.Start())

	// 200 lines of 8 KiB each is 1.6 MiB of output. Whatever reached the log,
	// it is a small fraction of that.
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	must.Less(t, 8*maxLogMessage*200, buf.Len(),
		must.Sprint("a controller wrote its way into the server log unchecked"))
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		must.Less(t, 4*maxLogMessage, len(line))
	}
}

func TestController_WantsBeforeItHasStarted(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	c := newController(context.Background(),
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}),
		pluginDir, t.TempDir(), testLogger(t))

	// Nothing is known about it yet. Treating it as interested keeps a
	// submission from slipping past a controller that might have rejected it.
	must.True(t, c.Wants("mutate", "register", "job"))

	running, err := c.Running()
	must.False(t, running)
	must.ErrorIs(t, err, ErrNotRunning)

	_, _, err = c.acquire()
	must.ErrorIs(t, err, ErrNotRunning)
}

func TestDescribeStartFailure(t *testing.T) {
	ci.Parallel(t)

	plain := errors.New("the plugin said no")
	must.Eq(t, plain, describeStartFailure(plain, "/data/admission"))

	wrapped := describeStartFailure(fs.ErrPermission, "/data/admission")
	must.StrContains(t, wrapped.Error(), "noexec")
	must.StrContains(t, wrapped.Error(), "/data/admission")
	must.ErrorIs(t, wrapped, fs.ErrPermission)
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
