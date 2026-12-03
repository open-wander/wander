// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Task Change Mode Tests
//
// Project: Wander
//
// Tests for Apply against a lifecycle that records what it was asked to do.
// -------------------------------------------------------------------------------

package changemode

import (
	"context"
	"errors"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
)

// -------------------------------------------------------------------------
// FIXTURES
// -------------------------------------------------------------------------

// recordingLifecycle records restarts, signals and kills, and fails every
// signal with signalErr when it is set.
type recordingLifecycle struct {
	restarts  []*structs.TaskEvent
	signals   []string
	kills     []*structs.TaskEvent
	signalErr error
}

// Restart records the restart event and reports success.
func (r *recordingLifecycle) Restart(_ context.Context, event *structs.TaskEvent, _ bool) error {
	r.restarts = append(r.restarts, event)
	return nil
}

// Signal records the signal name and returns signalErr.
func (r *recordingLifecycle) Signal(_ *structs.TaskEvent, signal string) error {
	r.signals = append(r.signals, signal)
	return r.signalErr
}

// Kill records the kill event and reports success.
func (r *recordingLifecycle) Kill(_ context.Context, event *structs.TaskEvent) error {
	r.kills = append(r.kills, event)
	return nil
}

// IsRunning reports a running task.
func (r *recordingLifecycle) IsRunning() bool {
	return true
}

// -------------------------------------------------------------------------
// APPLY
// -------------------------------------------------------------------------

// TestApply runs Apply for each kind of change. Noop must do nothing, restart
// must win over signals, each signal must be sent, and a signal that cannot be
// parsed or sent must kill the task as failed.
func TestApply(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name         string
		change       Change
		signalErr    error
		expRestarts  int
		expSignals   []string
		expKill      bool
		expKillWords string
	}{
		{
			name:   "noop",
			change: Change{Source: "Test", Message: "changed"},
		},
		{
			name:        "restart wins over signals",
			change:      Change{Source: "Test", Message: "changed", Restart: true, Signals: []string{"SIGHUP"}},
			expRestarts: 1,
		},
		{
			name:       "signals",
			change:     Change{Source: "Test", Message: "changed", Signals: []string{"SIGHUP", "SIGUSR1"}},
			expSignals: []string{"SIGHUP", "SIGUSR1"},
		},
		{
			name:         "unparseable signal",
			change:       Change{Source: "Test", Message: "changed", Signals: []string{"SIGNOPE"}},
			expKill:      true,
			expKillWords: "Test failed to parse signal",
		},
		{
			name:         "signal fails",
			change:       Change{Source: "Test", Message: "changed", Signals: []string{"SIGHUP"}},
			signalErr:    errors.New("synthetic failure"),
			expSignals:   []string{"SIGHUP"},
			expKill:      true,
			expKillWords: "Test failed to send signals",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lc := &recordingLifecycle{signalErr: tc.signalErr}
			err := Apply(context.Background(), lc, testlog.HCLogger(t), tc.change)
			must.Eq(t, tc.expKill, err != nil)

			must.Len(t, tc.expRestarts, lc.restarts)
			for _, event := range lc.restarts {
				must.Eq(t, structs.TaskRestartSignal, event.Type)
				must.Eq(t, tc.change.Message, event.DisplayMessage)
			}
			must.Eq(t, tc.expSignals, lc.signals)

			if !tc.expKill {
				must.SliceEmpty(t, lc.kills)
				return
			}
			must.Len(t, 1, lc.kills)
			must.True(t, lc.kills[0].FailsTask)
			must.StrContains(t, lc.kills[0].DisplayMessage, tc.expKillWords)
		})
	}
}
