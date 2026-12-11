// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package vaultclient

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"

	metrics "github.com/armon/go-metrics"
	hclog "github.com/hashicorp/go-hclog"
	vaultapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/helper/useragent"
	"github.com/open-wander/wander/lib/delayheap"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// TokenDeriverFunc takes in an allocation and a set of tasks and derives a
// wrapped token for all the tasks, from the nomad server. All the derived
// wrapped tokens will be unwrapped using the vault API client.
type TokenDeriverFunc func(*structs.Allocation, []string, *vaultapi.Client) (map[string]string, error)

// renewalRetryLease is the lease, in seconds, that a failed renewal with an
// increment of 0 is retried against, so it does not retry at once.
const renewalRetryLease = 30

// VaultClient is the interface which nomad client uses to interact with vault and
// periodically renews tokens. LoginWithJWT logs in to the JWT
// auth method with a task's workload identity token and role, LookupSelf
// reads a token's own properties, such as whether it can be renewed, and
// LifetimeWatcher watches a token that cannot be renewed until it is due for
// replacement.
type VaultClient interface {
	// Start starts the token renewal loop
	Start()

	// Stop stops the token renewal loop and ends renewals in progress
	Stop()

	// DeriveToken contacts the nomad server and fetches wrapped tokens for
	// a set of tasks. The wrapped tokens will be unwrapped using vault and
	// returned.
	DeriveToken(*structs.Allocation, []string) (map[string]string, error)

	// RenewToken renews a token with the given increment and adds it to
	// the min-heap for periodic renewal.
	RenewToken(string, int) (<-chan error, error)

	// StopRenewToken removes the token from the min-heap, stopping its
	// renewal.
	StopRenewToken(string) error

	LoginWithJWT(ctx context.Context, jwt, role string) (*vaultapi.SecretAuth, error)
	LookupSelf(ctx context.Context, token string) (*vaultapi.Secret, error)
	LifetimeWatcher(token string, ttl time.Duration) (*vaultapi.LifetimeWatcher, error)
}

// Implementation of VaultClient interface to interact with vault and perform
// token renewals periodically.
type vaultClient struct {
	// tokenDeriver is a function pointer passed in by the client to derive
	// tokens by making RPC calls to the nomad server. The wrapped tokens
	// returned by the nomad server will be unwrapped by this function
	// using the vault API client.
	tokenDeriver TokenDeriverFunc

	// running indicates if the renewal loop is active or not
	running bool

	// client is the API client to interact with vault. It is never changed
	// after NewVaultClient, which is what lets requestClient copy it without
	// a lock.
	client *vaultapi.Client

	// updateCh is the channel to notify heap modifications to the renewal
	// loop
	updateCh chan struct{}

	// stopCh is the channel to trigger termination of renewal loop
	stopCh chan struct{}

	// ctx is cancelled by Stop, which ends any renewal still waiting on Vault
	ctx    context.Context
	cancel context.CancelFunc

	// renewals tracks the renewals the loop has started, so Stop can wait
	// for them
	renewals sync.WaitGroup

	// heap holds the tokens being renewed, ordered by next renewal time
	heap *delayheap.DelayHeap

	// config is the configuration to connect to vault
	config *config.VaultConfig

	// lock guards running and heap. No Vault call is made while holding it.
	lock   sync.RWMutex
	logger hclog.Logger
}

// vaultClientRenewalRequest is a request object for renewal of a token.
type vaultClientRenewalRequest struct {
	// errCh is the channel into which any renewal error will be sent to
	errCh chan error

	// id is the token to renew
	id string

	// increment is the duration for which the token should be renewed for
	increment int
}

// ID returns the token, which the renewal heap indexes requests by. A token
// has no namespace.
func (r *vaultClientRenewalRequest) ID() string { return r.id }

// Namespace returns no namespace, as renewal requests are keyed by token alone.
func (r *vaultClientRenewalRequest) Namespace() string { return "" }

// Data returns the request itself, which the renewal loop reads back from the
// heap.
func (r *vaultClientRenewalRequest) Data() any { return r }

// NewVaultClient returns a new vault client from the given config.
func NewVaultClient(config *config.VaultConfig, logger hclog.Logger, tokenDeriver TokenDeriverFunc) (*vaultClient, error) {
	if config == nil {
		return nil, fmt.Errorf("nil vault config")
	}

	logger = logger.Named("vault")

	ctx, cancel := context.WithCancel(context.Background())
	c := &vaultClient{
		config: config,
		stopCh: make(chan struct{}),
		ctx:    ctx,
		cancel: cancel,
		// Update channel should be a buffered channel
		updateCh:     make(chan struct{}, 1),
		heap:         delayheap.NewDelayHeap(),
		logger:       logger,
		tokenDeriver: tokenDeriver,
	}

	if !config.IsEnabled() {
		return c, nil
	}

	// Get the Vault API configuration
	apiConf, err := config.ApiConfig()
	if err != nil {
		logger.Error("error creating vault API config", "error", err)
		return nil, err
	}

	// Create the Vault API client
	client, err := vaultapi.NewClient(apiConf)
	if err != nil {
		logger.Error("error creating vault client", "error", err)
		return nil, err
	}

	// Set our Nomad user agent
	useragent.SetHeaders(client)

	// SetHeaders above will replace all headers, make this call second
	if config.Namespace != "" {
		logger.Debug("configuring Vault namespace", "namespace", config.Namespace)
		client.SetNamespace(config.Namespace)
	}

	c.client = client

	return c, nil
}

// isEntry reports whether req is the heap's entry for its token, rather than
// absent or replaced by another request for the same token. Lock should be
// held before calling this method.
func (c *vaultClient) isEntry(req *vaultClientRenewalRequest) bool {
	return c.heap.Get(req.ID(), req.Namespace()) == req
}

// isRunning returns true if the client is running.
func (c *vaultClient) isRunning() bool {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.running
}

// Start starts the renewal loop of vault client
func (c *vaultClient) Start() {
	c.lock.Lock()
	defer c.lock.Unlock()

	if !c.config.IsEnabled() || c.running {
		return
	}

	c.running = true

	go c.run()
}

// Stop stops the renewal loop of vault client, ends any renewal still waiting
// on Vault, and waits for the renewals the loop started to return.
func (c *vaultClient) Stop() {
	c.lock.Lock()
	if !c.config.IsEnabled() || !c.running {
		c.lock.Unlock()
		return
	}
	c.running = false
	close(c.stopCh)
	c.cancel()
	c.lock.Unlock()

	// A renewal needs the lock to finish, so this waits only once it is free
	c.renewals.Wait()
}

// requestClient returns a shallow copy of the Vault API client with token set.
// The copy shares the client's HTTP client and headers, such as the namespace,
// so a request needs neither the client lock nor a new client: Clone would
// read the VAULT_* environment and CA files again for every request.
func (c *vaultClient) requestClient(token string) *vaultapi.Client {
	client := c.client.WithRequestCallbacks()
	client.SetToken(token)
	return client
}

// DeriveToken takes in an allocation and a set of tasks and for each of the
// task, it derives a vault token from nomad server and unwraps it using vault.
// The return value is a map containing all the unwrapped tokens indexed by the
// task name.
func (c *vaultClient) DeriveToken(alloc *structs.Allocation, taskNames []string) (map[string]string, error) {
	if !c.config.IsEnabled() {
		return nil, fmt.Errorf("vault client not enabled")
	}
	if !c.isRunning() {
		return nil, fmt.Errorf("vault client is not running")
	}

	// Unwrapping sets the wrapping token on the client it is given, so it gets a copy
	tokens, err := c.tokenDeriver(alloc, taskNames, c.requestClient(""))
	if err != nil {
		c.logger.Error("error deriving token", "error", err, "alloc_id", alloc.ID, "task_names", taskNames)
		return nil, err
	}

	return tokens, nil
}

// LoginWithJWT logs in to the configured JWT auth mount with a workload
// identity token and role, and returns the new token's auth data. The role is
// always sent, empty when unset, so Vault falls back to its default role.
func (c *vaultClient) LoginWithJWT(ctx context.Context, jwt, role string) (*vaultapi.SecretAuth, error) {
	if !c.config.IsEnabled() {
		return nil, fmt.Errorf("vault client not enabled")
	}
	if !c.isRunning() {
		return nil, structs.NewRecoverableError(fmt.Errorf("vault client is not running"), true)
	}
	mount := c.config.JWTAuthBackendPath
	if mount == "" {
		mount = config.DefaultVaultJWTAuthBackendPath
	}

	// The agent environment's VAULT_TOKEN must never travel with a login
	secret, err := c.requestClient("").Logical().WriteWithContext(ctx, "auth/"+mount+"/login", map[string]any{
		"jwt":  jwt,
		"role": role,
	})
	if err != nil {
		return nil, loginError(mount, err)
	}
	if secret == nil || secret.Auth == nil || secret.Auth.ClientToken == "" {
		return nil, structs.NewRecoverableError(fmt.Errorf("Vault login at auth/%s returned no token", mount), true)
	}
	return secret.Auth, nil
}

// loginError marks a failed login as recoverable or not, as requestError does.
// Vault refusing the token or the role is final.
func loginError(mount string, err error) error {
	return requestError(fmt.Errorf("Vault login at auth/%s failed: %w", mount, err))
}

// requestError marks a failed Vault request as recoverable or not. A 4xx other
// than 412 or 429 is final, because Vault would refuse the same request again;
// anything else, such as Vault being unreachable or rate limiting, is retried.
func requestError(err error) error {
	var resp *vaultapi.ResponseError
	if errors.As(err, &resp) && resp.StatusCode >= 400 && resp.StatusCode < 500 &&
		resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusPreconditionFailed {
		return err
	}
	return structs.NewRecoverableError(err, true)
}

// LookupSelf looks up a token's own properties, such as whether it can be
// renewed, its remaining ttl and its type, using the token itself. Errors are
// marked recoverable or not as requestError does.
func (c *vaultClient) LookupSelf(ctx context.Context, token string) (*vaultapi.Secret, error) {
	if !c.config.IsEnabled() {
		return nil, fmt.Errorf("vault client not enabled")
	}
	if token == "" {
		return nil, fmt.Errorf("missing token")
	}

	secret, err := c.requestClient(token).Auth().Token().LookupSelfWithContext(ctx)
	if err != nil {
		return nil, requestError(fmt.Errorf("Vault token lookup failed: %w", err))
	}
	return secret, nil
}

// LifetimeWatcher returns a Vault API lifetime watcher for token, which cannot
// be renewed and expires ttl from now. Once started, it reports on its DoneCh
// when the token is due for replacement by a new login, and makes no Vault
// calls, as renewal is disabled.
func (c *vaultClient) LifetimeWatcher(token string, ttl time.Duration) (*vaultapi.LifetimeWatcher, error) {
	if !c.config.IsEnabled() {
		return nil, fmt.Errorf("vault client not enabled")
	}
	return newLifetimeWatcher(c.client, token, ttl)
}

// newLifetimeWatcher returns a lifetime watcher on client for token, which
// cannot be renewed and expires ttl from now, with renewal disabled.
func newLifetimeWatcher(client *vaultapi.Client, token string, ttl time.Duration) (*vaultapi.LifetimeWatcher, error) {
	return client.NewLifetimeWatcher(&vaultapi.LifetimeWatcherInput{
		Secret:        &vaultapi.Secret{Auth: &vaultapi.SecretAuth{ClientToken: token, LeaseDuration: int(ttl / time.Second)}},
		RenewBehavior: vaultapi.RenewBehaviorRenewDisabled,
	})
}

// RenewToken renews the supplied token for a given duration (in seconds) and
// adds it to the min-heap so that it is renewed periodically by the renewal
// loop. Any error returned during renewal will be written to a buffered
// channel and the channel is returned instead of an actual error. This helps
// the caller be notified of a renewal failure asynchronously for appropriate
// actions to be taken. The caller of this function need not have to close the
// error channel.
func (c *vaultClient) RenewToken(token string, increment int) (<-chan error, error) {
	if token == "" {
		err := fmt.Errorf("missing token")
		return nil, err
	}
	if increment < 0 {
		err := fmt.Errorf("increment cannot be negative")
		return nil, err
	}

	// Create a buffered error channel
	errCh := make(chan error, 1)

	// Create a renewal request for the token
	renewalReq := &vaultClientRenewalRequest{
		errCh:     errCh,
		id:        token,
		increment: increment,
	}

	// Perform the renewal of the token and send any error to the dedicated
	// error channel.
	if err := c.renew(renewalReq, false); err != nil {
		c.logger.Error("error during renewal of token", "error", err)
		metrics.IncrCounter([]string{"client", "vault", "renew_token_failure"}, 1)
		return nil, err
	}

	return errCh, nil
}

// renew renews a token and schedules its next renewal in the heap at a random
// point in its new lease, to avoid spikes in the number of renewals. The Vault
// call runs without the lock and with a context Stop cancels, so a slow Vault
// holds up neither other renewals nor StopRenewToken and Stop. The result is
// dropped when the client stops, or the token's renewal is stopped or
// replaced, while the call runs. tracked says the renewal loop claimed req as
// the heap's entry for its token; RenewToken passes false.
func (c *vaultClient) renew(req *vaultClientRenewalRequest, tracked bool) error {
	if req == nil {
		return fmt.Errorf("nil renewal request")
	}
	if req.errCh == nil {
		return fmt.Errorf("renewal request error channel nil")
	}

	c.lock.RLock()
	running := c.running
	c.lock.RUnlock()

	var invalid error
	switch {
	case !c.config.IsEnabled():
		invalid = fmt.Errorf("vault client not enabled")
	case !running:
		invalid = fmt.Errorf("vault client is not running")
	case req.id == "":
		invalid = fmt.Errorf("missing id in renewal request")
	case req.increment < 0:
		invalid = fmt.Errorf("increment cannot be negative")
	}
	if invalid != nil {
		// A renewal the loop started reports nothing once the client stops
		if !tracked {
			close(req.errCh)
		}
		return invalid
	}

	var renewalErr error
	leaseDuration := req.increment
	if leaseDuration < 1 {
		leaseDuration = renewalRetryLease
	}
	renewResp, err := c.client.Auth().Token().RenewTokenAsSelfWithContext(c.ctx, req.id, req.increment)
	if err != nil {
		renewalErr = fmt.Errorf("failed to renew the vault token: %v", err)
	} else if renewResp == nil || renewResp.Auth == nil {
		renewalErr = fmt.Errorf("failed to renew the vault token")
	} else {
		// Don't set this if renewal fails
		leaseDuration = renewResp.Auth.LeaseDuration
	}

	// Determine the next renewal time
	renewalDuration := helper.RenewalTime(rand.Intn, time.Duration(leaseDuration)*time.Second)
	next := time.Now().Add(renewalDuration)

	c.lock.Lock()
	defer c.lock.Unlock()

	if !c.running {
		// Stop cancelled the call, and nothing reads the result once the client stops
		return fmt.Errorf("vault client is not running")
	}
	if tracked && !c.isEntry(req) {
		// StopRenewToken, or a new request for the same token, took over while Vault answered
		return nil
	}

	fatal := false
	if renewalErr != nil &&
		(strings.Contains(renewalErr.Error(), "lease not found or lease is not renewable") ||
			strings.Contains(renewalErr.Error(), "invalid lease ID") ||
			strings.Contains(renewalErr.Error(), "lease is not renewable") ||
			strings.Contains(renewalErr.Error(), "token not found") ||
			strings.Contains(renewalErr.Error(), "permission denied")) {
		fatal = true
	} else if renewalErr != nil {
		c.logger.Debug("renewal error details", "req.increment", req.increment, "lease_duration", leaseDuration, "renewal_duration", renewalDuration)
		c.logger.Error("failed to renew token due to a non-fatal error; retrying",
			"error", renewalErr, "period", next)
	}

	if c.heap.Contains(req) {
		if fatal {
			// If encountered with an error where in a token is not
			// valid at all with vault, and if that item is tracked by
			// the renewal loop, stop renewing it by removing the
			// corresponding heap entry.
			if err := c.heap.Remove(req); err != nil {
				return fmt.Errorf("failed to remove heap entry: %v", err)
			}

			// Report the fatal error to the client
			req.errCh <- renewalErr
			close(req.errCh)

			return renewalErr
		}

		// If the identifier is already tracked, this indicates a
		// subsequent renewal. In this case, update the existing
		// element in the heap with the new renewal time.
		if err := c.heap.Update(req, next); err != nil {
			return fmt.Errorf("failed to update heap entry. err: %v", err)
		}
	} else {
		if fatal {
			// If encountered with an error where in a token is not
			// valid at all with vault, and if that item is not tracked
			// by renewal loop, don't add it.

			// Report the fatal error to the client
			req.errCh <- renewalErr
			close(req.errCh)

			return renewalErr
		}

		// If the identifier is not already tracked, this is a first
		// renewal request. In this case, add an entry into the heap
		// with the next renewal time.
		if err := c.heap.Push(req, next); err != nil {
			return fmt.Errorf("failed to push an entry to heap.  err: %v", err)
		}
	}

	// The loop picks the next renewal again, since this one may now be due first
	c.signalUpdate()
	return nil
}

// signalUpdate tells the renewal loop that the heap changed, so it picks the
// next renewal again. Lock should be held before calling this method.
func (c *vaultClient) signalUpdate() {
	if c.running {
		select {
		case c.updateCh <- struct{}{}:
		default:
		}
	}
}

// run is the renewal loop which performs the periodic renewals of the tokens.
func (c *vaultClient) run() {
	if !c.config.IsEnabled() {
		return
	}

	var renewalCh <-chan time.Time
	for c.config.IsEnabled() && c.isRunning() {
		// Fetches the candidate for next renewal
		renewalReq, renewalTime := c.nextRenewal()
		if renewalTime.IsZero() {
			// If the heap is empty, or every token in it is being
			// renewed, don't do anything
			renewalCh = nil
		} else {
			now := time.Now()
			if renewalTime.After(now) {
				// Compute the duration after which the item
				// needs renewal and set the renewalCh to fire
				// at that time.
				renewalDuration := time.Until(renewalTime)
				renewalCh = time.After(renewalDuration)
			} else {
				// If the renewals of multiple items are too
				// close to each other and by the time the
				// entry is fetched from heap it might be past
				// the current time (by a small margin). In
				// which case, fire immediately.
				renewalCh = time.After(0)
			}
		}

		select {
		case <-renewalCh:
			c.startRenewal(renewalReq)
		case <-c.updateCh:
			continue
		case <-c.stopCh:
			c.logger.Debug("stopped")
			return
		}
	}
}

// startRenewal renews req in its own goroutine, so a slow Vault response does
// not hold up other renewals. It first moves req to the back of the heap, with
// a zero time, so the loop does not pick it again while the renewal runs. It
// skips req when the client has stopped or req is no longer the heap's entry
// for its token. Stop waits for the goroutine.
func (c *vaultClient) startRenewal(req *vaultClientRenewalRequest) {
	c.lock.Lock()
	defer c.lock.Unlock()

	if !c.running || !c.isEntry(req) {
		return
	}
	if err := c.heap.Update(req, time.Time{}); err != nil {
		// The heap's error names the token, so it is not logged
		c.logger.Debug("token renewal is no longer in the heap; skipping it")
		return
	}
	c.renewals.Go(func() {
		if err := c.renew(req, true); err != nil && c.ctx.Err() == nil {
			c.logger.Error("error renewing token", "error", err)
			metrics.IncrCounter([]string{"client", "vault", "renew_token_error"}, 1)
		}
	})
}

// StopRenewToken removes the item from the heap which represents the given
// token.
func (c *vaultClient) StopRenewToken(token string) error {
	return c.stopRenew(token)
}

// stopRenew removes the given identifier from the heap and signals the renewal
// loop to compute the next best candidate for renewal. A renewal of it that is
// still waiting on Vault is dropped when it returns.
func (c *vaultClient) stopRenew(id string) error {
	c.lock.Lock()
	defer c.lock.Unlock()

	node := c.heap.Get(id, "")
	if node == nil {
		return nil
	}
	if err := c.heap.Remove(node); err != nil {
		return fmt.Errorf("failed to remove heap entry: %v", err)
	}

	// Signal an update to the renewal loop.
	c.signalUpdate()
	return nil
}

// nextRenewal returns the root element of the min-heap, which represents the
// next element to be renewed and the time at which the renewal needs to be
// triggered.
func (c *vaultClient) nextRenewal() (*vaultClientRenewalRequest, time.Time) {
	c.lock.RLock()
	defer c.lock.RUnlock()

	// Fetches the root element in the min-heap
	nextEntry := c.heap.Peek()
	if nextEntry == nil {
		return nil, time.Time{}
	}

	return nextEntry.Node.(*vaultClientRenewalRequest), nextEntry.WaitUntil
}
