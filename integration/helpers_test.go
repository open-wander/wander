// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Integration Test Helpers
//
// Project: Wander
//
// Polling for tests that read state the cluster converges on, and helpers that
// run a test job and read its allocs. Only reads are polled: a write is sent
// once, so a slow response is never resent to another server.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"
	tcexec "github.com/testcontainers/testcontainers-go/exec"

	"github.com/open-wander/wander/api"
)

// -------------------------------------------------------------------------
// POLLING
// -------------------------------------------------------------------------

// pollGap is the pause between two attempts of an eventually check.
const pollGap = time.Second

// eventually retries check until it returns nil, and fails the test with the
// last error check returned if timeout passes first.
func eventually(t *testing.T, timeout time.Duration, check func() error) {
	t.Helper()
	must.Wait(t, wait.InitialSuccess(
		wait.ErrorFunc(check),
		wait.Timeout(timeout),
		wait.Gap(pollGap),
	))
}

// settle retries check like eventually, but returns the last error instead of
// failing the test, for cleanups that must go on to the next one.
func settle(timeout time.Duration, check func() error) error {
	deadline := time.Now().Add(timeout)
	for {
		err := check()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(pollGap)
	}
}

// httpStatus returns the status code of an API error, or 0 if err is not one.
func httpStatus(err error) int {
	if resp, ok := errors.AsType[api.UnexpectedResponseError](err); ok {
		return resp.StatusCode()
	}
	return 0
}

// -------------------------------------------------------------------------
// NODE CONTAINERS
// -------------------------------------------------------------------------

// execIn runs argv in the container of the compose service svc and returns its
// output and exit code. An error means the command could not be run at all.
func execIn(svc string, argv ...string) (string, int, error) {
	ctx := context.Background()
	ctr, err := cluster.ServiceContainer(ctx, svc)
	if err != nil {
		return "", 0, err
	}
	code, r, err := ctr.Exec(ctx, argv, tcexec.Multiplexed())
	if err != nil {
		return "", 0, err
	}
	out, err := io.ReadAll(r)
	return strings.TrimSpace(string(out)), code, err
}

// mustExec runs argv in svc and fails the test unless it exits 0.
func mustExec(t *testing.T, svc string, argv ...string) string {
	t.Helper()
	out, code, err := execIn(svc, argv...)
	must.NoError(t, err)
	must.Eq(t, 0, code, must.Sprintf("%v in %s: %s", argv, svc, out))
	return out
}

// agentctl runs agentctl with verb in svc, which stops, starts, restarts or
// reloads the supervised agent without taking the container down.
func agentctl(t *testing.T, svc, verb string) {
	t.Helper()
	mustExec(t, svc, "agentctl", verb)
}

// -------------------------------------------------------------------------
// JOBS
// -------------------------------------------------------------------------

// jobTimeout bounds how long a test job may take to place and start its
// allocs.
const jobTimeout = 2 * time.Minute

// runJob registers jobs/<name>.wander.hcl through client and purges the job in
// t.Cleanup. It returns the job's ID.
func runJob(t *testing.T, client *api.Client, name string) string {
	t.Helper()
	return runJobAs(t, client, name, "", "", nil)
}

// runJobAs registers jobs/<name>.wander.hcl like runJob, with vars as the
// job's HCL variables. A non-empty id replaces the job's ID and name, and a
// non-empty namespace puts the job there, so one file can run several times
// at once. The job is purged in t.Cleanup.
func runJobAs(t *testing.T, client *api.Client, name, id, namespace string, vars map[string]string) string {
	t.Helper()
	job := registerJob(t, client, name, id, namespace, vars)
	t.Cleanup(func() {
		q := &api.WriteOptions{Namespace: *job.Namespace}
		if _, _, err := client.Jobs().Deregister(*job.ID, true, q); err != nil {
			t.Logf("purge job %s: %v", *job.ID, err)
		}
	})
	return *job.ID
}

// registerJob parses jobs/<name>.wander.hcl with vars and registers it, as
// runJobAs describes, but leaves the job in place. Registering a job that
// runs already updates it.
func registerJob(t *testing.T, client *api.Client, name, id, namespace string, vars map[string]string) *api.Job {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("jobs", name+".wander.hcl"))
	must.NoError(t, err)

	var varFile strings.Builder
	for k, v := range vars {
		fmt.Fprintf(&varFile, "%s = %q\n", k, v)
	}
	job, err := client.Jobs().ParseHCLOpts(&api.JobsParseRequest{
		JobHCL:       string(src),
		Variables:    varFile.String(),
		Canonicalize: true,
	})
	must.NoError(t, err)
	if id != "" {
		job.ID, job.Name = &id, &id
	}
	if namespace != "" {
		job.Namespace = &namespace
	}
	_, _, err = client.Jobs().Register(job, nil)
	must.NoError(t, err)
	return job
}

// runningAllocs waits until jobID has want allocs running and returns them.
// Allocs in any other state are not counted.
func runningAllocs(t *testing.T, client *api.Client, jobID string, want int) []*api.AllocationListStub {
	t.Helper()
	return runningAllocsIn(t, client, "", jobID, want)
}

// runningAllocsIn is runningAllocs for a job in namespace; an empty namespace
// is the client's own.
func runningAllocsIn(t *testing.T, client *api.Client, namespace, jobID string, want int) []*api.AllocationListStub {
	t.Helper()
	var running []*api.AllocationListStub
	eventually(t, jobTimeout, func() error {
		allocs, _, err := client.Jobs().Allocations(jobID, false, &api.QueryOptions{Namespace: namespace})
		if err != nil {
			return err
		}
		running = nil
		for _, a := range allocs {
			if a.ClientStatus == api.AllocClientStatusRunning {
				running = append(running, a)
			}
		}
		if len(running) != want {
			return fmt.Errorf("%d of %d allocs of %s running, want %d", len(running), len(allocs), jobID, want)
		}
		return nil
	})
	return running
}

// allocFile returns the file at path in an alloc's directory, read through the
// fs API. The API refuses paths under a task's secrets/ directory.
func allocFile(client *api.Client, allocID, path string) (string, error) {
	alloc, _, err := client.Allocations().Info(allocID, nil)
	if err != nil {
		return "", err
	}
	r, err := client.AllocFS().Cat(alloc, path, nil)
	if err != nil {
		return "", err
	}
	defer r.Close()

	b, err := io.ReadAll(r)
	return string(b), err
}
