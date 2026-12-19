// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Identity Tokens and Renewal Tests
//
// Project: Wander
//
// Covers which tokens an owner's set accepts, when they fall due for renewal,
// the renewal loop's retry and stop rules, and adapting a renewal call to one
// owner.
// -------------------------------------------------------------------------------

package identitytoken

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"
)

// -------------------------------------------------------------------------
// TOKENS
// -------------------------------------------------------------------------

// TestTokens_Accept offers a token to an identity that holds none, or holds
// one expiring in an hour. Only a first token or one that expires later may
// replace what the identity holds.
func TestTokens_Accept(t *testing.T) {
	ci.Parallel(t)

	current := testToken(t, time.Now().Add(time.Hour))
	cases := []struct {
		name     string
		held     string
		offered  string
		accepted bool
	}{
		{name: "first token", offered: current, accepted: true},
		{name: "empty token", held: current, offered: ""},
		{name: "same token", held: current, offered: current},
		{name: "expires sooner", held: current, offered: testToken(t, time.Now().Add(time.Minute))},
		{name: "expires later", held: current, offered: testToken(t, time.Now().Add(2*time.Hour)), accepted: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wi := &structs.WorkloadIdentity{Name: "vault_default"}
			tokens := NewTokens()
			if tc.held != "" {
				must.True(t, tokens.Accept(wi, tc.held))
			}

			must.Eq(t, tc.accepted, tokens.Accept(wi, tc.offered))
			want := tc.held
			if tc.accepted {
				want = tc.offered
			}
			must.Eq(t, want, tokens.Get("vault_default"))
		})
	}
}

// TestTokens_RenewalTimes accepts a token for an identity with a TTL and one
// for an identity without. Only the first gets a renewal time, which falls
// before its token expires and is due by then.
func TestTokens_RenewalTimes(t *testing.T) {
	ci.Parallel(t)

	exp := time.Now().Add(time.Hour)
	tokens := NewTokens()
	tokens.Accept(&structs.WorkloadIdentity{Name: "reporter"}, testToken(t, exp))
	must.False(t, tokens.Renewing())

	tokens.Accept(&structs.WorkloadIdentity{Name: "vault_default", TTL: time.Hour}, testToken(t, exp))
	must.True(t, tokens.Renewing())
	until := tokens.UntilNext()
	must.Positive(t, until)
	must.Less(t, time.Until(exp), until)
	must.SliceEmpty(t, tokens.Due(time.Now()))
	must.Eq(t, []string{"vault_default"}, tokens.Due(exp))
}

// TestTokens_All_Copy changes the map All returns. The tokens held must not
// change.
func TestTokens_All_Copy(t *testing.T) {
	ci.Parallel(t)

	token := testToken(t, time.Now().Add(time.Hour))
	tokens := NewTokens()
	tokens.Accept(&structs.WorkloadIdentity{Name: "vault_default"}, token)

	all := tokens.All()
	all["vault_default"] = "changed"
	must.Eq(t, token, tokens.Get("vault_default"))
}

// -------------------------------------------------------------------------
// RENEWAL
// -------------------------------------------------------------------------

// testRenewal counts renewal calls, failing the first ones with errs, and
// records the tokens delivered.
type testRenewal struct {
	t         *testing.T
	mu        sync.Mutex
	errs      []error
	calls     int
	delivered []string
}

// renew issues a token that expires in an hour for each name, after returning
// each queued error once.
func (r *testRenewal) renew(names []string) (map[string]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if len(r.errs) > 0 {
		err := r.errs[0]
		r.errs = r.errs[1:]
		return nil, err
	}
	renewed := make(map[string]string, len(names))
	for _, name := range names {
		renewed[name] = testToken(r.t, time.Now().Add(time.Hour))
	}
	return renewed, nil
}

// state returns the call count and how many deliveries there were.
func (r *testRenewal) state() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls, len(r.delivered)
}

// TestRenewer_Run renews a token that falls due within half a second, against
// renewals that succeed, fail once in a way a retry can fix, or fail for good.
// The renewed token must be delivered and held after one or two calls, and a
// renewal that fails for good must be tried once and never delivered.
func TestRenewer_Run(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name          string
		errs          []error
		wantCalls     int
		wantDelivered int
	}{
		{name: "renewed", wantCalls: 1, wantDelivered: 1},
		{name: "retried", errs: []error{structs.NewRecoverableError(errors.New("no leader"), true)}, wantCalls: 2, wantDelivered: 1},
		{name: "stopped", errs: []error{errors.New("alloc is terminal")}, wantCalls: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wi := &structs.WorkloadIdentity{Name: "vault_default", TTL: time.Hour}
			tokens := NewTokens()
			first := testToken(t, time.Now().Add(time.Second))
			tokens.Accept(wi, first)

			renewal := &testRenewal{t: t, errs: tc.errs}
			renewer := &Renewer{
				Tokens: tokens,
				Renew:  renewal.renew,
				Deliver: func(_ context.Context, renewed map[string]string) error {
					renewal.mu.Lock()
					renewal.delivered = append(renewal.delivered, renewed["vault_default"])
					renewal.mu.Unlock()
					tokens.Accept(wi, renewed["vault_default"])
					return nil
				},
				Backoff: 10 * time.Millisecond,
				Logger:  testlog.HCLogger(t),
			}
			ctx := t.Context()
			go renewer.Run(ctx)

			must.Wait(t, wait.InitialSuccess(
				wait.BoolFunc(func() bool { calls, _ := renewal.state(); return calls >= tc.wantCalls }),
				wait.Timeout(5*time.Second),
				wait.Gap(10*time.Millisecond),
			))
			time.Sleep(200 * time.Millisecond)
			calls, delivered := renewal.state()
			must.Eq(t, tc.wantCalls, calls)
			must.Eq(t, tc.wantDelivered, delivered)
			if tc.wantDelivered > 0 {
				must.NotEq(t, first, tokens.Get("vault_default"))
			}
		})
	}
}

// TestRenewer_Run_StopsWithContext ends the context before a token falls due.
// The renewal must never be called.
func TestRenewer_Run_StopsWithContext(t *testing.T) {
	ci.Parallel(t)

	tokens := NewTokens()
	tokens.Accept(&structs.WorkloadIdentity{Name: "vault_default", TTL: time.Hour}, testToken(t, time.Now().Add(time.Second)))
	renewal := &testRenewal{t: t}
	renewer := &Renewer{
		Tokens:  tokens,
		Renew:   renewal.renew,
		Deliver: func(context.Context, map[string]string) error { return nil },
		Backoff: 10 * time.Millisecond,
		Logger:  testlog.HCLogger(t),
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		renewer.Run(ctx)
	}()
	cancel()
	<-done

	calls, _ := renewal.state()
	must.Zero(t, calls)
}

// TestOwnerRenewal renews two identities of task web against a reply that
// also carries a token for task api. The call must name web's identities, and
// only web's tokens may come back; an error must pass through unchanged.
func TestOwnerRenewal(t *testing.T) {
	ci.Parallel(t)

	web, api := structs.TaskIdentityOwner("web"), structs.TaskIdentityOwner("api")
	alloc := &structs.Allocation{ID: "alloc"}
	var gotAlloc *structs.Allocation
	var gotRefs []*structs.WorkloadIdentityRef
	renew := OwnerRenewal(web, func() *structs.Allocation { return alloc },
		func(a *structs.Allocation, refs []*structs.WorkloadIdentityRef) ([]*structs.SignedWorkloadIdentity, error) {
			gotAlloc, gotRefs = a, refs
			// The reporter token names only its task, as a 0.2.x leader
			// returns it through a server that forwarded the request.
			return []*structs.SignedWorkloadIdentity{
				{Owner: web, IdentityName: "vault_default", Token: "web-vault"},
				{TaskName: "web", IdentityName: "reporter", Token: "web-reporter"},
				{Owner: api, IdentityName: "vault_default", Token: "api-vault"},
			}, nil
		})

	tokens, err := renew([]string{"vault_default", "reporter"})
	must.NoError(t, err)
	must.Eq(t, alloc, gotAlloc)
	must.Eq(t, []*structs.WorkloadIdentityRef{
		{Owner: web, TaskName: "web", IdentityName: "vault_default"},
		{Owner: web, TaskName: "web", IdentityName: "reporter"},
	}, gotRefs)
	must.Eq(t, map[string]string{"vault_default": "web-vault", "reporter": "web-reporter"}, tokens)

	failure := structs.NewRecoverableError(errors.New("no leader"), true)
	failing := OwnerRenewal(web, func() *structs.Allocation { return alloc },
		func(*structs.Allocation, []*structs.WorkloadIdentityRef) ([]*structs.SignedWorkloadIdentity, error) {
			return nil, failure
		})
	_, err = failing([]string{"vault_default"})
	must.Eq(t, failure, err)
}
