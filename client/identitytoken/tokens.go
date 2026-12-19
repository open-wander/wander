// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Identity Tokens and Renewal
//
// Project: Wander
//
// Holds one owner's current named identity tokens and renews them as each
// falls due. An owner is anything in a task group with named identities, and
// each kind keeps only its own delivery: where the tokens go once accepted.
// -------------------------------------------------------------------------------

package identitytoken

import (
	"cmp"
	"context"
	"maps"
	"math/rand"
	"sync"
	"time"

	log "github.com/hashicorp/go-hclog"

	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/nomad/structs"
)

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

// A failed renewal, login, token lookup or Vault token derive that can be
// retried waits 5 seconds, four times longer each retry, up to 3 minutes.
const (
	retryBaseline = 5 * time.Second
	retryLimit    = 3 * time.Minute
)

// RetryBackoff returns how long to wait before retry number attempt of a
// failed renewal, login, token lookup or Vault token derive.
func RetryBackoff(attempt int) time.Duration {
	return helper.ExponentialBackoff(retryBaseline, retryLimit, attempt)
}

// -------------------------------------------------------------------------
// TOKENS
// -------------------------------------------------------------------------

// Tokens holds one owner's current named identity tokens and when each is due
// for renewal. It never calls out while holding its lock.
type Tokens struct {
	lock    sync.Mutex
	current map[string]string
	renewAt map[string]time.Time
}

// NewTokens returns an empty set of tokens. Every owner with named identities
// gets one.
func NewTokens() *Tokens {
	return &Tokens{
		current: make(map[string]string),
		renewAt: make(map[string]time.Time),
	}
}

// Accept makes token the identity's current token when the identity has none
// yet or token expires later, and reports whether it did. For an identity with
// a TTL it also sets when to renew the token.
func (tk *Tokens) Accept(wi *structs.WorkloadIdentity, token string) bool {
	tk.lock.Lock()
	defer tk.lock.Unlock()
	current, ok := tk.current[wi.Name]
	if token == "" || token == current || (ok && !Expiry(token).After(Expiry(current))) {
		return false
	}
	tk.current[wi.Name] = token
	if wi.TTL > 0 {
		tk.renewAt[wi.Name] = time.Now().Add(helper.RenewalTime(rand.Intn, time.Until(Expiry(token))))
	}
	return true
}

// Get returns the identity's current token, or "" when there is none for it
// yet.
func (tk *Tokens) Get(name string) string {
	tk.lock.Lock()
	defer tk.lock.Unlock()
	return tk.current[name]
}

// All returns a copy of every current token keyed by identity name, as an
// owner saves them to recover after a client restart.
func (tk *Tokens) All() map[string]string {
	tk.lock.Lock()
	defer tk.lock.Unlock()
	return maps.Clone(tk.current)
}

// Renewing reports whether any token has a renewal time, which is when the
// owner needs a renewal loop at all.
func (tk *Tokens) Renewing() bool {
	tk.lock.Lock()
	defer tk.lock.Unlock()
	return len(tk.renewAt) > 0
}

// Due returns the names of the identities whose renewal time has come by now.
// The order is not defined.
func (tk *Tokens) Due(now time.Time) []string {
	tk.lock.Lock()
	defer tk.lock.Unlock()
	var names []string
	for name, at := range tk.renewAt {
		if !at.After(now) {
			names = append(names, name)
		}
	}
	return names
}

// UntilNext returns how long until the earliest renewal time. The renewal loop
// only runs while at least one is set.
func (tk *Tokens) UntilNext() time.Duration {
	tk.lock.Lock()
	defer tk.lock.Unlock()
	var next time.Time
	for _, at := range tk.renewAt {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return time.Until(next)
}

// -------------------------------------------------------------------------
// RENEWAL
// -------------------------------------------------------------------------

// Renewer renews one owner's tokens as each falls due. Renew asks the servers
// for new tokens by identity name, and Deliver hands them to the owner, which
// accepts the ones that expire later. Backoff is the retry baseline, or
// retryBaseline when zero.
type Renewer struct {
	Tokens  *Tokens
	Renew   func(names []string) (map[string]string, error)
	Deliver func(ctx context.Context, tokens map[string]string) error
	Backoff time.Duration
	Logger  log.Logger
}

// Run renews tokens until ctx ends or a renewal fails for good. It retries a
// recoverable failure with backoff, and backs off when renewed tokens are due
// again at once, as under clock skew, instead of spinning.
func (r *Renewer) Run(ctx context.Context) {
	timer, stop := helper.NewStoppedTimer()
	defer stop()

	attempt := 0
	for {
		wait := r.Tokens.UntilNext()
		if attempt > 0 {
			wait = helper.ExponentialBackoff(cmp.Or(r.Backoff, retryBaseline), retryLimit, attempt-1)
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		names := r.Tokens.Due(time.Now())
		if len(names) == 0 {
			continue
		}
		renewed, err := r.Renew(names)
		switch {
		case err == nil:
			if err := r.Deliver(ctx, renewed); err != nil {
				r.Logger.Error("failed to deliver renewed identity tokens", "error", err)
			}
			if len(r.Tokens.Due(time.Now())) == 0 {
				attempt = 0
				continue
			}
			r.Logger.Warn("renewed identity tokens are already due for renewal", "attempt", attempt)
			attempt++
		case structs.IsRecoverable(err):
			r.Logger.Warn("failed to renew identity tokens, retrying", "attempt", attempt, "error", err)
			attempt++
		default:
			r.Logger.Error("failed to renew identity tokens, renewal stopped", "error", err)
			return
		}
	}
}

// RenewFunc asks the servers to re-sign named identity tokens of an
// allocation's tasks or services, and returns the new tokens.
type RenewFunc func(alloc *structs.Allocation, refs []*structs.WorkloadIdentityRef) ([]*structs.SignedWorkloadIdentity, error)

// OwnerRenewal adapts a client's renewal call to one owner: it names the
// identities as refs for the owner and keeps only that owner's tokens from the
// reply, keyed by identity name.
func OwnerRenewal(owner structs.WorkloadIdentityOwner, alloc func() *structs.Allocation, renew RenewFunc) func([]string) (map[string]string, error) {
	return func(names []string) (map[string]string, error) {
		refs := make([]*structs.WorkloadIdentityRef, 0, len(names))
		for _, name := range names {
			ref := &structs.WorkloadIdentityRef{Owner: owner, IdentityName: name}
			ref.Canonicalize()
			refs = append(refs, ref)
		}
		signed, err := renew(alloc(), refs)
		if err != nil {
			return nil, err
		}
		// A 0.2.x leader names only the task on the tokens it returns
		for _, s := range signed {
			s.Canonicalize()
		}
		return structs.OwnerTokens(signed, owner), nil
	}
}
