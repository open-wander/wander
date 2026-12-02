// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package executor

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/testutil"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/plugins/shared/structs"
	"github.com/shoenig/test/must"
)

const (
	launcherEnv    = "WANDER_TEST_EXECUTOR_LAUNCHER"
	launcherOutEnv = "WANDER_TEST_EXECUTOR_LAUNCHER_OUT"
)

// launcherResult is what the launcher process reports to the test.
type launcherResult struct {
	Reattach structs.ReattachConfig
	Pid      int
	AllocDir string
}

// TestExecutorLauncher is not a test. The tests below run the test binary again
// with launcherEnv set, so that this function plays the part of the agent that
// starts an executor and then exits.
func TestExecutorLauncher(t *testing.T) {
	if os.Getenv(launcherEnv) == "" {
		t.Skip("helper process of the executor reattach tests")
	}

	testCmd := testExecutorCommandWithChroot(t)
	execCmd := testCmd.command
	execCmd.Cmd = "/bin/sleep"
	execCmd.Args = []string{"1000"}
	execCmd.ResourceLimits = true

	ex, client, err := CreateExecutor(testlog.HCLogger(t), nil, &ExecutorConfig{
		LogFile:     os.Getenv(launcherEnv),
		LogLevel:    "debug",
		FSIsolation: true,
	})
	must.NoError(t, err)

	ps, err := ex.Launch(execCmd)
	must.NoError(t, err)

	out, err := json.Marshal(launcherResult{
		Reattach: *structs.ReattachConfigFromGoPlugin(client.ReattachConfig()),
		Pid:      ps.Pid,
		AllocDir: testCmd.allocDir.AllocDir,
	})
	must.NoError(t, err)
	must.NoError(t, os.WriteFile(os.Getenv(launcherOutEnv), out, 0o600))

	// Exit without stopping the executor, as an agent does when it is
	// restarted. The read end of the executor's stderr pipe closes with it.
	// os.Exit skips this test's cleanups, so the parent test removes the
	// allocation directory.
	os.Exit(0)
}

// TestExecutor_ExecAfterLauncherExit asserts that a task's executor survives
// the exit of the process that started it and still runs commands in the task,
// as `alloc exec` does after a client restart. Reattaching inside the process
// that started the executor would not show this: that process keeps reading
// the executor's stderr.
func TestExecutor_ExecAfterLauncherExit(t *testing.T) {
	ci.Parallel(t)
	testutil.ExecCompatible(t)

	dir := t.TempDir()
	outFile := dir + "/launcher.json"

	cmd := exec.Command(os.Args[0], "-test.run=^TestExecutorLauncher$", "-test.v")
	cmd.Env = append(os.Environ(),
		launcherEnv+"="+dir+"/executor.log",
		launcherOutEnv+"="+outFile,
	)
	launcherOut, err := cmd.CombinedOutput()
	must.NoError(t, err, must.Sprintf("launcher: %s", launcherOut))

	raw, err := os.ReadFile(outFile)
	must.NoError(t, err)
	var res launcherResult
	must.NoError(t, json.Unmarshal(raw, &res))

	rc, err := structs.ReattachConfigToGoPlugin(&res.Reattach)
	must.NoError(t, err)
	ex, _, err := ReattachToExecutor(rc, testlog.HCLogger(t))
	must.NoError(t, err)
	t.Cleanup(func() {
		_ = ex.Shutdown("SIGKILL", 0)
		// Kill on the plugin client waits for an executor that may be gone,
		// so the processes are signalled directly.
		_ = syscall.Kill(rc.Pid, syscall.SIGKILL)
		_ = syscall.Kill(res.Pid, syscall.SIGKILL)
		_ = os.RemoveAll(res.AllocDir)
	})

	// Several runs, as a single one may pass by chance of timing.
	for i := 0; i < 3; i++ {
		out, code, err := ex.Exec(time.Now().Add(10*time.Second), "/bin/echo", []string{"hello"})
		must.NoError(t, err, must.Sprintf("exec %d after the launcher exited", i))
		must.Eq(t, 0, code)
		must.Eq(t, "hello", strings.TrimSpace(string(out)))
	}

	// The executor is still the process the launcher started.
	must.NoError(t, syscall.Kill(rc.Pid, 0), must.Sprint("the executor process is gone"))
	_, err = ex.Version()
	must.NoError(t, err)
}
