// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Vault Leases
//
// Project: Wander
//
// Keeps the Vault leases of a task's dynamic secrets, such as database
// credentials, alive while the task runs, and revokes them once the task no
// longer holds the credentials. A KV secret has no lease and never gets here.
// -------------------------------------------------------------------------------

package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/go-hclog"
	vaultapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/client/config"
)

// Lease is the Vault lease of one read, which the named secrets share. A
// lease restored from the hook's saved state has only its ID.
type Lease struct {
	ID        string
	Duration  time.Duration
	Renewable bool
	Secrets   []string
}

// Leases renews a task's Vault leases with the task's current Vault token
// until each one runs out, and revokes them when asked.
type Leases struct {
	client *vaultapi.Client
	logger hclog.Logger
	ended  func(Lease, error)

	mu       sync.Mutex
	watchers map[string]*vaultapi.LifetimeWatcher
}

// NewLeases returns Leases that reach the client's Vault cluster with token,
// in the task's Vault namespace or else the agent's. ended is called once for
// each lease that can no longer be renewed, with the error that ended it,
// unless the lease was revoked or its renewal stopped first.
func NewLeases(cc *config.Config, namespace, token string, logger hclog.Logger, ended func(Lease, error)) (*Leases, error) {
	if cc.VaultConfig == nil || !cc.VaultConfig.IsEnabled() {
		return nil, errors.New("vault is not enabled on this client")
	}
	apiConf, err := cc.VaultConfig.ApiConfig()
	if err != nil {
		return nil, err
	}
	client, err := vaultapi.NewClient(apiConf)
	if err != nil {
		return nil, err
	}
	client.SetToken(token)
	if namespace == "" {
		namespace = cc.VaultConfig.Namespace
	}
	if namespace != "" {
		client.SetNamespace(namespace)
	}
	return &Leases{
		client:   client,
		logger:   logger,
		ended:    ended,
		watchers: make(map[string]*vaultapi.LifetimeWatcher),
	}, nil
}

// SetToken makes later renewals and revocations use token, the task's new
// Vault token.
func (l *Leases) SetToken(token string) {
	l.client.SetToken(token)
}

// Renew keeps lease alive until it reaches its maximum TTL or Vault stops
// renewing it, retrying through errors until the lease runs out. A lease
// restored without its duration is looked up first, so the renewal knows when
// it ends.
func (l *Leases) Renew(lease Lease) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.watchers[lease.ID]; ok {
		return
	}
	// The watcher is set up in the goroutine, so a lookup never blocks the caller
	l.watchers[lease.ID] = nil
	go l.watch(lease)
}

// watch renews lease until it ends or is stopped, and reports an end that
// nobody asked for.
func (l *Leases) watch(lease Lease) {
	if lease.Duration == 0 {
		ttl, renewable, err := l.lookup(lease.ID)
		if err != nil {
			l.finish(lease, err)
			return
		}
		lease.Duration, lease.Renewable = ttl, renewable
	}

	w, err := l.client.NewLifetimeWatcher(&vaultapi.LifetimeWatcherInput{
		Secret: &vaultapi.Secret{
			LeaseID:       lease.ID,
			LeaseDuration: int(lease.Duration / time.Second),
			Renewable:     lease.Renewable,
		},
		RenewBehavior: vaultapi.RenewBehaviorIgnoreErrors,
	})
	if err != nil {
		l.finish(lease, err)
		return
	}

	l.mu.Lock()
	if _, ok := l.watchers[lease.ID]; !ok {
		l.mu.Unlock()
		return
	}
	l.watchers[lease.ID] = w
	l.mu.Unlock()

	go w.Start()
	l.finish(lease, <-w.DoneCh())
}

// finish forgets lease and calls ended, unless the lease was revoked or its
// renewal stopped, which forget it first.
func (l *Leases) finish(lease Lease, err error) {
	l.mu.Lock()
	_, live := l.watchers[lease.ID]
	delete(l.watchers, lease.ID)
	l.mu.Unlock()
	if live {
		l.ended(lease, err)
	}
}

// lookup returns a lease's remaining TTL and whether Vault will renew it.
// Vault's default policy allows any token to look a lease up.
func (l *Leases) lookup(id string) (time.Duration, bool, error) {
	s, err := l.client.Sys().Lookup(id)
	if err != nil {
		return 0, false, err
	}
	if s == nil || s.Data == nil {
		return 0, false, fmt.Errorf("no data for lease %q", id)
	}
	n, ok := s.Data["ttl"].(json.Number)
	if !ok {
		return 0, false, fmt.Errorf("lease %q has no ttl", id)
	}
	ttl, err := n.Int64()
	if err != nil {
		return 0, false, fmt.Errorf("lease %q: bad ttl: %w", id, err)
	}
	renewable, _ := s.Data["renewable"].(bool)
	return time.Duration(ttl) * time.Second, renewable, nil
}

// Revoke stops renewing the leases and revokes each one. Vault's default
// policy does not allow sys/leases/revoke, so a lease Vault refuses to revoke
// is logged and left to run out at its TTL.
func (l *Leases) Revoke(ctx context.Context, ids []string) {
	for _, id := range ids {
		l.forget(id)
		if err := l.client.Sys().RevokeWithContext(ctx, id); err != nil {
			l.logger.Warn("failed to revoke Vault lease, it ends at its TTL", "lease_id", id, "error", err)
		}
	}
}

// Stop stops renewing every lease without revoking any, for a client that
// shuts down while its tasks keep running.
func (l *Leases) Stop() {
	l.mu.Lock()
	ids := make([]string, 0, len(l.watchers))
	for id := range l.watchers {
		ids = append(ids, id)
	}
	l.mu.Unlock()
	for _, id := range ids {
		l.forget(id)
	}
}

// forget stops renewing a lease, so its end is not reported.
func (l *Leases) forget(id string) {
	l.mu.Lock()
	w := l.watchers[id]
	delete(l.watchers, id)
	l.mu.Unlock()
	if w != nil {
		w.Stop()
	}
}
