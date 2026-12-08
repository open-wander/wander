// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Login Tests
//
// Project: Wander
//
// Covers logging in with a usable identity token, waiting for one, retrying a
// failure a retry can fix, returning a refusal to the caller, and stopping when
// the context ends while waiting or backing off.
// -------------------------------------------------------------------------------

package identitylogin

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// testToken signs a token with a throwaway Ed25519 key that expires in an
// hour.
func testToken(t *testing.T) string {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	must.NoError(t, err)
	claims := jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
	must.NoError(t, err)
	return signed
}

// testBackoff waits a millisecond between login attempts, so a retried login
// does not hold a test up.
func testBackoff(int) time.Duration {
	return time.Millisecond
}

// testBackend answers each login with the next error in errs, and with result
// once they run out. It records every token it was given.
type testBackend struct {
	mu     sync.Mutex
	errs   []error
	result Result
	jwts   []string
	onCall func()
}

// Name returns how messages refer to the test service.
func (b *testBackend) Name() string {
	return "Test"
}

// Login records jwt and answers with the next queued error or the result.
func (b *testBackend) Login(_ context.Context, jwt string) (Result, error) {
	b.mu.Lock()
	b.jwts = append(b.jwts, jwt)
	var err error
	if len(b.errs) > 0 {
		err, b.errs = b.errs[0], b.errs[1:]
	}
	onCall := b.onCall
	b.mu.Unlock()
	if onCall != nil {
		onCall()
	}
	if err != nil {
		return Result{}, err
	}
	return b.result, nil
}

// calls returns the tokens the backend was given, in order.
func (b *testBackend) calls() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.jwts...)
}

// -------------------------------------------------------------------------
// TESTS
// -------------------------------------------------------------------------

// TestLogin logs in with a usable token against backends that succeed, refuse,
// or fail in a way a retry can fix, once with the context ending at that
// failure. Success returns the result, a refusal comes back unchanged after
// one call, a failure a retry can fix is retried with the same token, and the
// context's end stops the retry. A run of retried failures emits one event.
func TestLogin(t *testing.T) {
	ci.Parallel(t)

	want := Result{Token: "service-token", Accessor: "accessor", Renewable: true, TTL: time.Minute}
	refusal := errors.New("role not found")
	sealed := structs.NewRecoverableError(errors.New("sealed"), true)
	retrying := []string{"Test: failed to log in, retrying: sealed"}
	cases := []struct {
		name     string
		errs     []error
		cancelOn bool
		calls    int
		events   []string
		wantErr  error
	}{
		{name: "success", calls: 1},
		{name: "refused", errs: []error{refusal}, calls: 1, wantErr: refusal},
		{name: "retried", errs: []error{sealed}, calls: 2, events: retrying},
		{name: "retried twice", errs: []error{sealed, sealed}, calls: 3, events: retrying},
		{
			name:     "context ends during backoff",
			errs:     []error{sealed},
			cancelOn: true,
			calls:    1,
			wantErr:  context.Canceled,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			token := testToken(t)
			backend := &testBackend{errs: tc.errs, result: want}
			if tc.cancelOn {
				backend.onCall = cancel
			}
			var events []string
			emit := func(e *structs.TaskEvent) { events = append(events, e.DisplayMessage) }

			got, err := Login(ctx, backend, "test_identity", func() string { return token }, emit, testBackoff, testlog.HCLogger(t))
			must.Eq(t, tc.events, events)
			calls := backend.calls()
			must.Len(t, tc.calls, calls)
			for _, call := range calls {
				must.Eq(t, token, call)
			}
			if tc.wantErr != nil {
				must.ErrorIs(t, err, tc.wantErr)
				must.Eq(t, Result{}, got)
				return
			}
			must.NoError(t, err)
			must.Eq(t, want, got)
		})
	}
}

// TestLogin_WaitsForToken has no usable token on the first read. Login must
// report the wait, then log in with the token once it appears.
func TestLogin_WaitsForToken(t *testing.T) {
	ci.Parallel(t)

	token := testToken(t)
	var mu sync.Mutex
	reads := 0
	current := func() string {
		mu.Lock()
		defer mu.Unlock()
		reads++
		if reads == 1 {
			return ""
		}
		return token
	}
	var events []string
	emit := func(e *structs.TaskEvent) { events = append(events, e.DisplayMessage) }
	backend := &testBackend{result: Result{Token: "service-token"}}

	got, err := Login(context.Background(), backend, "test_identity", current, emit, testBackoff, testlog.HCLogger(t))
	must.NoError(t, err)
	must.Eq(t, "service-token", got.Token)
	must.Eq(t, []string{"Test: waiting for a usable test_identity workload identity token"}, events)
	must.Eq(t, []string{token}, backend.calls())
}

// TestLogin_ContextEndsWhileWaiting never has a usable token and ends the
// context on the first wait. Login must return the context's error without
// calling the backend.
func TestLogin_ContextEndsWhileWaiting(t *testing.T) {
	ci.Parallel(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	backend := &testBackend{}

	_, err := Login(ctx, backend, "test_identity", func() string { return "" }, func(*structs.TaskEvent) { cancel() }, testBackoff, testlog.HCLogger(t))
	must.ErrorIs(t, err, context.Canceled)
	must.SliceEmpty(t, backend.calls())
}
