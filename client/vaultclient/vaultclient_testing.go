// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package vaultclient

import (
	"context"
	"maps"
	"sync"
	"time"

	vaultapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/structs"
)

// MockVaultClient is used for testing the vaultclient integration and is safe
// for concurrent access. LoginWithJWTFn and LookupSelfFn, when set, control
// LoginWithJWT and LookupSelf; otherwise they return a renewable service token.
type MockVaultClient struct {
	// stoppedTokens tracks the tokens that have stopped renewing
	stoppedTokens []string

	// renewTokens are the tokens that have been renewed and their error
	// channels
	renewTokens map[string]chan error

	// renewTokenErrors is used to return an error when the RenewToken is called
	// with the given token
	renewTokenErrors map[string]error

	// deriveTokenErrors maps an allocation ID and tasks to an error when the
	// token is derived
	deriveTokenErrors map[string]map[string]error

	// DeriveTokenFn allows the caller to control the DeriveToken function. If
	// not set an error is returned if found in DeriveTokenErrors and otherwise
	// a token is generated and returned
	DeriveTokenFn func(a *structs.Allocation, tasks []string) (map[string]string, error)

	LoginWithJWTFn  func(ctx context.Context, jwt, role string) (*vaultapi.SecretAuth, error)
	LookupSelfFn    func(ctx context.Context, token string) (*vaultapi.Secret, error)
	renewIncrements map[string]int

	mu sync.Mutex
}

// NewMockVaultClient returns a MockVaultClient for testing
func NewMockVaultClient() *MockVaultClient { return &MockVaultClient{} }

func (vc *MockVaultClient) DeriveToken(a *structs.Allocation, tasks []string) (map[string]string, error) {
	vc.mu.Lock()
	defer vc.mu.Unlock()

	if vc.DeriveTokenFn != nil {
		return vc.DeriveTokenFn(a, tasks)
	}

	tokens := make(map[string]string, len(tasks))
	for _, task := range tasks {
		if tasks, ok := vc.deriveTokenErrors[a.ID]; ok {
			if err, ok := tasks[task]; ok {
				return nil, err
			}
		}

		tokens[task] = uuid.Generate()
	}

	return tokens, nil
}

func (vc *MockVaultClient) SetDeriveTokenError(allocID string, tasks []string, err error) {
	vc.mu.Lock()
	defer vc.mu.Unlock()

	if vc.deriveTokenErrors == nil {
		vc.deriveTokenErrors = make(map[string]map[string]error, 10)
	}

	if _, ok := vc.deriveTokenErrors[allocID]; !ok {
		vc.deriveTokenErrors[allocID] = make(map[string]error, 10)
	}

	for _, task := range tasks {
		vc.deriveTokenErrors[allocID][task] = err
	}
}

func (vc *MockVaultClient) RenewToken(token string, interval int) (<-chan error, error) {
	vc.mu.Lock()
	defer vc.mu.Unlock()

	if err, ok := vc.renewTokenErrors[token]; ok {
		return nil, err
	}

	renewCh := make(chan error)
	if vc.renewTokens == nil {
		vc.renewTokens = make(map[string]chan error, 10)
		vc.renewIncrements = make(map[string]int, 10)
	}
	vc.renewTokens[token] = renewCh
	vc.renewIncrements[token] = interval
	return renewCh, nil
}

// RenewTokenIncrements returns the increment each token's renewal was started
// with, keyed by token.
func (vc *MockVaultClient) RenewTokenIncrements() map[string]int {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	return maps.Clone(vc.renewIncrements)
}

func (vc *MockVaultClient) SetRenewTokenError(token string, err error) {
	vc.mu.Lock()
	defer vc.mu.Unlock()

	if vc.renewTokenErrors == nil {
		vc.renewTokenErrors = make(map[string]error, 10)
	}

	vc.renewTokenErrors[token] = err
}

func (vc *MockVaultClient) StopRenewToken(token string) error {
	vc.mu.Lock()
	defer vc.mu.Unlock()

	vc.stoppedTokens = append(vc.stoppedTokens, token)
	return nil
}

func (vc *MockVaultClient) Start() {}

func (vc *MockVaultClient) Stop() {}

func (vc *MockVaultClient) GetConsulACL(string, string) (*vaultapi.Secret, error) { return nil, nil }

// LoginWithJWT calls LoginWithJWTFn when set, and otherwise returns a new
// renewable service token with a one-minute lease.
func (vc *MockVaultClient) LoginWithJWT(ctx context.Context, jwt, role string) (*vaultapi.SecretAuth, error) {
	vc.mu.Lock()
	fn := vc.LoginWithJWTFn
	vc.mu.Unlock()
	if fn != nil {
		return fn(ctx, jwt, role)
	}
	return &vaultapi.SecretAuth{ClientToken: uuid.Generate(), Renewable: true, LeaseDuration: 60}, nil
}

// LookupSelf calls LookupSelfFn when set, and otherwise reports a renewable
// service token with a one-minute ttl.
func (vc *MockVaultClient) LookupSelf(ctx context.Context, token string) (*vaultapi.Secret, error) {
	vc.mu.Lock()
	fn := vc.LookupSelfFn
	vc.mu.Unlock()
	if fn != nil {
		return fn(ctx, token)
	}
	return &vaultapi.Secret{Data: map[string]any{"renewable": true, "ttl": 60, "type": "service"}}, nil
}

// LifetimeWatcher returns a real Vault API lifetime watcher for token, as the
// Vault client does. Renewal is disabled, so it never calls its empty client.
func (vc *MockVaultClient) LifetimeWatcher(token string, ttl time.Duration) (*vaultapi.LifetimeWatcher, error) {
	return newLifetimeWatcher(new(vaultapi.Client), token, ttl)
}

// StoppedTokens tracks the tokens that have stopped renewing
func (vc *MockVaultClient) StoppedTokens() []string {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	return vc.stoppedTokens
}

// RenewTokens are the tokens that have been renewed and their error
// channels
func (vc *MockVaultClient) RenewTokens() map[string]chan error {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	return vc.renewTokens
}

// RenewTokenErrors is used to return an error when the RenewToken is called
// with the given token
func (vc *MockVaultClient) RenewTokenErrors() map[string]error {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	return vc.renewTokenErrors
}

// DeriveTokenErrors maps an allocation ID and tasks to an error when the
// token is derived
func (vc *MockVaultClient) DeriveTokenErrors() map[string]map[string]error {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	return vc.deriveTokenErrors
}
