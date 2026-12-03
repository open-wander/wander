// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Task Change Mode
//
// Project: Wander
//
// What a task runner hook does to its task after a value the task reads, such
// as a token or a rendered template, changes: restart it, signal it, or leave
// it alone. The Vault, template and identity hooks share this one behaviour.
// -------------------------------------------------------------------------------

package changemode

import (
	"context"
	"fmt"
	"os"

	"github.com/hashicorp/consul-template/signals"
	"github.com/hashicorp/go-hclog"
	multierror "github.com/hashicorp/go-multierror"

	ti "github.com/open-wander/wander/client/allocrunner/taskrunner/interfaces"
	"github.com/open-wander/wander/nomad/structs"
)

// Change is one change to act on. Source prefixes kill messages, and Message
// is the display message of restart and signal events.
type Change struct {
	Source  string
	Message string
	Restart bool
	Signals []string
}

// Apply restarts the task when the change asks for a restart, and otherwise
// sends each signal. A change with no restart and no signals does nothing. It
// returns the reason when a signal failed and the task was killed.
func Apply(ctx context.Context, lc ti.TaskLifecycle, logger hclog.Logger, c Change) error {
	if c.Restart {
		_ = lc.Restart(ctx, structs.NewTaskEvent(structs.TaskRestartSignal).SetDisplayMessage(c.Message), false)
		return nil
	}
	if len(c.Signals) == 0 {
		return nil
	}

	// Parse every signal first so a bad name never leaves the task half-signalled
	parsed := make([]os.Signal, 0, len(c.Signals))
	for _, name := range c.Signals {
		sig, err := signals.Parse(name)
		if err != nil {
			return killed(ctx, lc, logger, fmt.Errorf("%s failed to parse signal: %w", c.Source, err))
		}
		parsed = append(parsed, sig)
	}

	var mErr multierror.Error
	for i, name := range c.Signals {
		event := structs.NewTaskEvent(structs.TaskSignaling).SetTaskSignal(parsed[i]).SetDisplayMessage(c.Message)
		if err := lc.Signal(event, name); err != nil {
			_ = multierror.Append(&mErr, err)
		}
	}
	if err := mErr.ErrorOrNil(); err != nil {
		return killed(ctx, lc, logger, fmt.Errorf("%s failed to send signals %v: %w", c.Source, parsed, err))
	}
	return nil
}

// KillFailed kills the task as failed, with msg as the kill event's display
// message. Callers log the cause themselves.
func KillFailed(ctx context.Context, lc ti.TaskLifecycle, msg string) {
	_ = lc.Kill(ctx, structs.NewTaskEvent(structs.TaskKilling).SetFailsTask().SetDisplayMessage(msg))
}

// killed logs reason, kills the task as failed with it, and returns it so that
// Apply's caller learns the task is going away.
func killed(ctx context.Context, lc ti.TaskLifecycle, logger hclog.Logger, reason error) error {
	logger.Error("killing task after a change", "error", reason)
	KillFailed(ctx, lc, reason.Error())
	return reason
}
