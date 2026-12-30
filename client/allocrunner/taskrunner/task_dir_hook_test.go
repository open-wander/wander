// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/plugins/drivers"
	"github.com/shoenig/test/must"
)

// A task that is stopped while its chroot is built must not count as failed,
// and must not be taken to have a complete directory when it is restored.
func TestTaskDirHook_Prestart_Cancel(t *testing.T) {
	ci.Parallel(t)
	ci.SkipTestWithoutRootAccess(t)

	host := t.TempDir()
	must.NoError(t, os.WriteFile(filepath.Join(host, "tool"), []byte("tool"), 0o644))

	alloc := mock.BatchAlloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	conf, cleanup := testTaskRunnerConfig(t, alloc, task.Name)
	defer cleanup()
	conf.ClientConfig.ChrootEnv = map[string]string{host: "/opt"}

	tr, err := NewTaskRunner(conf)
	must.NoError(t, err)
	tr.driverCapabilities.FSIsolation = drivers.FSIsolationChroot
	hook := newTaskDirHook(tr, testlog.HCLogger(t))
	embedded := filepath.Join(conf.TaskDir.Dir, "opt", "tool")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	resp := interfaces.TaskPrestartResponse{}
	must.NoError(t, hook.Prestart(ctx, &interfaces.TaskPrestartRequest{}, &resp))
	must.MapEmpty(t, resp.State)
	must.FileNotExists(t, embedded)

	req := &interfaces.TaskPrestartRequest{PreviousState: resp.State}
	must.NoError(t, hook.Prestart(context.Background(), req, &resp))
	must.Eq(t, "true", resp.State[TaskDirHookIsDoneDataKey])
	must.FileExists(t, embedded)
}
