// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Login
//
// Project: Wander
//
// Logs in to a service such as Vault with a workload identity token. Each
// service is a backend that turns its own login reply into one result every
// caller shares, so waiting for a usable token and retrying a failed login are
// written once. What a refusal means is left to the caller.
// -------------------------------------------------------------------------------

package identitylogin

import (
	"context"
	"fmt"
	"time"

	log "github.com/hashicorp/go-hclog"

	"github.com/open-wander/wander/client/identitytoken"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/nomad/structs"
)

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

// While no usable identity token is there to log in with, the wait starts at a
// second, because the identity hook usually renews the token within seconds.
const (
	waitBaseline = time.Second
	waitLimit    = 30 * time.Second
)

// -------------------------------------------------------------------------
// TYPES
// -------------------------------------------------------------------------

// Result is what a login gives back: the service token, whether the service
// lets it be renewed, and how long it lasts as issued. Accessor names the
// token in logs without revealing it; it is empty when the service has none.
type Result struct {
	Token     string
	Accessor  string
	Renewable bool
	TTL       time.Duration
}

// Backend logs in to one service with a workload identity token. Name is how
// messages refer to the service. An error from Login that is not marked
// recoverable means the service refused the identity.
type Backend interface {
	Name() string
	Login(ctx context.Context, jwt string) (Result, error)
}

// Checker is a backend that can also say whether a token recovered after a
// client restart is still good. An error from Check marked recoverable means
// the service could not answer; any other means the token cannot be kept.
type Checker interface {
	Backend
	Check(ctx context.Context, token string) (Result, error)
}

// -------------------------------------------------------------------------
// LOGIN
// -------------------------------------------------------------------------

// Login waits until current returns a usable token for the named identity,
// then logs in to backend with it and retries failures marked recoverable
// after waiting backoff(attempt). It emits an event when it starts waiting for
// a token and at the first retried failure, so a task left pending shows why.
// It returns the result, the refusal, or the context's error when ctx ends
// first.
func Login(ctx context.Context, backend Backend, identity string, current func() string, emit func(*structs.TaskEvent), backoff func(attempt int) time.Duration, logger log.Logger) (Result, error) {
	say := func(format string, args ...any) {
		emit(structs.NewTaskEvent(structs.TaskHookMessage).SetDisplayMessage(
			backend.Name() + ": " + fmt.Sprintf(format, args...)))
	}
	waitBackoff := func(attempt int) time.Duration {
		return helper.ExponentialBackoff(waitBaseline, waitLimit, attempt)
	}
	onWait := func(attempt int) {
		if attempt == 0 {
			say("waiting for a usable %s workload identity token", identity)
		}
		logger.Debug("waiting for a usable workload identity token", "identity", identity, "attempt", attempt)
	}

	for attempt := 0; ; attempt++ {
		jwt, err := identitytoken.Wait(ctx, current, waitBackoff, onWait)
		if err != nil {
			return Result{}, err
		}

		result, err := backend.Login(ctx, jwt)
		if err == nil {
			return result, nil
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		if !structs.IsRecoverable(err) {
			return Result{}, err
		}
		if attempt == 0 {
			say("failed to log in, retrying: %v", err)
		}

		wait := backoff(attempt)
		logger.Error(fmt.Sprintf("failed to log in to %s", backend.Name()), "error", err, "recoverable", true, "backoff", wait)
		if !helper.SleepContext(ctx, wait) {
			return Result{}, ctx.Err()
		}
	}
}
