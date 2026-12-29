// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Recovery Rehearsal
//
// Project: Wander
//
// Runs the recovery runbook of docs/operations/admission-controllers.md against
// real controller processes: a controller that refuses every job is taken out of
// a namespace's way with a reload, a controller that is down is moved to the
// ignore policy with a reload, and both are then restored. Every key the
// runbook tells an operator to change is read out of the document, so the
// document cannot drift from what is rehearsed.
// -------------------------------------------------------------------------------

package admission

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"

	protocol "github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// runbookPath is the document this rehearsal runs, from this directory.
const runbookPath = "../../docs/operations/admission-controllers.md"

// readRunbook returns the runbook and fails the test when it is gone, so that
// a moved document is a failure rather than a silently skipped rehearsal.
func readRunbook(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(runbookPath)
	must.NoError(t, err, must.Sprintf("the recovery runbook is at %s", runbookPath))
	return string(content)
}

// mustDocument fails unless the runbook tells an operator to do what the
// rehearsal is about to do.
func mustDocument(t *testing.T, runbook string, instructions ...string) {
	t.Helper()
	for _, instruction := range instructions {
		must.StrContains(t, runbook, instruction,
			must.Sprintf("the recovery runbook does not mention %q", instruction))
	}
}

// TestRecovery_SkipTheNamespace rehearses the first recovery step: a
// controller that refuses every job is taken out of one namespace's way with a
// reload, and put back the same way.
func TestRecovery_SkipTheNamespace(t *testing.T) {
	ci.Parallel(t)

	runbook := readRunbook(t)
	mustDocument(t, runbook,
		"Add the namespace to the",
		"`skip_namespaces`",
		"systemctl reload wander",
	)

	pluginDir, sum := testPluginDir(t, "strict")
	ccfg := testControllerConfig(t, "strict", "strict", sum, testPluginSpec{
		Roles:      []string{protocol.RoleValidate},
		Operations: []string{protocol.OperationRegister},
		Violations: []testViolation{{
			Code:    "policy.image_unsigned",
			Message: "the image is not signed",
		}},
	})

	cfg := testAdmissionConfig(t, pluginDir, ccfg)
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	stage := NewStage(m, testLogger(t))
	job := mock.Job()

	// Before recovery: every register in the namespace is refused, and the
	// error names the controller and its code.
	_, err := stage.Validate(registerContext(), job)
	must.Error(t, err)
	var refusal *Error
	must.True(t, errors.As(err, &refusal))
	must.Eq(t, []string{"policy.image_unsigned"}, refusal.Codes())
	must.Eq(t, []string{"strict"}, refusal.Controllers())

	// Step 2 of the runbook: add the namespace to skip_namespaces and reload.
	// The reload is in place, so the plugin is not restarted and no call in
	// flight is lost.
	pidBefore := m.Controllers()[0].pid()
	skipping := cfg.Copy()
	skipping.Controllers[0].SkipNamespaces = []string{structs.DefaultNamespace}
	must.NoError(t, m.Reload(skipping))
	must.Eq(t, pidBefore, m.Controllers()[0].pid(),
		must.Sprint("a skip_namespaces change restarted the plugin"))

	// The write now succeeds, and the skip is reported as a warning naming the
	// controller rather than passing unnoticed.
	rctx := registerContext()
	warnings, err := stage.Validate(rctx, job)
	must.NoError(t, err)
	must.Len(t, 1, warnings)
	must.StrContains(t, warnings[0].Error(), "strict")

	// It is recorded as skipped, so the record does not read as a pass.
	record := rctx.Record("fingerprint", job.ID)
	must.NotNil(t, record)
	must.Len(t, 1, record.Controllers)
	must.Eq(t, "strict", record.Controllers[0].Name)
	must.Eq(t, structs.AdmissionResultSkipped, record.Controllers[0].Result)

	// Step 4: the controller is restored by removing the entry and reloading.
	must.NoError(t, m.Reload(cfg))
	_, err = stage.Validate(registerContext(), job)
	must.Error(t, err)
}

// TestRecovery_IgnoreAControllerThatIsDown rehearses the other half of the
// first recovery step: a controller that cannot answer refuses every write
// under the default policy, and is skipped with a warning under ignore.
func TestRecovery_IgnoreAControllerThatIsDown(t *testing.T) {
	ci.Parallel(t)

	runbook := readRunbook(t)
	mustDocument(t, runbook,
		"failure_policy = \"ignore\"",
		"wander.controller_unavailable",
	)

	pluginDir, sum := testPluginDir(t, "down")
	ccfg := testControllerConfig(t, "down", "down", sum, testPluginSpec{
		Roles:       []string{protocol.RoleValidate},
		Operations:  []string{protocol.OperationRegister},
		ExitAfterMS: 300,
	})

	cfg := testAdmissionConfig(t, pluginDir, ccfg)
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	stage := NewStage(m, testLogger(t))
	job := mock.Job()

	// The plugin exits on its own, and the binary under plugin_dir is no
	// longer the one the configuration names, so the restart finds a checksum
	// mismatch and leaves it stopped. That is what an operator finds after a
	// crash and an unnoticed deployment of a different build.
	must.NoError(t, os.WriteFile(filepath.Join(pluginDir, "down"),
		[]byte("#!/bin/sh\nexit 0\n"), 0o755))

	// Under the default policy the write is refused, and it is reported as the
	// server's problem rather than the job's.
	var failure *Error
	must.Wait(t, wait.InitialSuccess(
		wait.ErrorFunc(func() error {
			_, err := stage.Validate(registerContext(), job)
			if err == nil {
				return errors.New("the controller is still answering")
			}
			if !errors.As(err, &failure) {
				return fmt.Errorf("unexpected error: %w", err)
			}
			return nil
		}),
		wait.Timeout(30*time.Second),
		wait.Gap(100*time.Millisecond),
	))
	must.Eq(t, 500, failure.StatusCode())
	must.Eq(t, []string{CodeControllerUnavailable}, failure.Codes())

	// Step 2 of the runbook, the other branch: move it to ignore and reload.
	ignoring := cfg.Copy()
	ignoring.Controllers[0].FailurePolicy = config.AdmissionFailurePolicyIgnore
	must.NoError(t, m.Reload(ignoring))

	rctx := registerContext()
	warnings, err := stage.Validate(rctx, job)
	must.NoError(t, err)
	must.Len(t, 1, warnings)
	must.StrContains(t, warnings[0].Error(), "down")

	// The failure is recorded, so a cluster running on ignore is not quiet
	// about it.
	record := rctx.Record("fingerprint", job.ID)
	must.NotNil(t, record)
	must.Len(t, 1, record.Controllers)
	must.Eq(t, structs.AdmissionResultFailed, record.Controllers[0].Result)
}

// TestRecovery_RunbookNamesTheMetricsAndTheTag keeps the runbook's diagnosis
// step honest: the metric names and the gossip tag it tells an operator to
// look at are the ones the code emits.
func TestRecovery_RunbookNamesTheMetricsAndTheTag(t *testing.T) {
	ci.Parallel(t)

	runbook := readRunbook(t)
	mustDocument(t, runbook,
		"wander.admission.calls",
		"wander.admission.call_duration",
		"wander.admission.skips",
		"wander.admission.rejections",
		"wander_admission",
		"server members -verbose",
	)

	// The metric names in the document are the ones emitted, prefix included.
	source, err := os.ReadFile("record.go")
	must.NoError(t, err)
	for _, name := range []string{"calls", "call_duration", "skips", "rejections"} {
		must.StrContains(t, string(source),
			`[]string{"wander", "admission", "`+name+`"}`)
	}

	// And the runbook's own anchors resolve, so its cross-references work.
	for _, anchor := range []string{
		"#where-the-binaries-live", "#failure-policy", "#recovery",
		"#downgrade-limits", "#upgrade-and-downgrade", "#threat-model",
	} {
		heading := strings.ReplaceAll(strings.TrimPrefix(anchor, "#"), "-", " ")
		must.True(t,
			strings.Contains(strings.ToLower(runbook), "# "+heading) ||
				strings.Contains(runbook, "{"+anchor+"}"),
			must.Sprintf("the runbook has no heading for %s", anchor))
	}
}
