// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	log "github.com/hashicorp/go-hclog"

	"github.com/open-wander/wander/client/allocrunner/interfaces"
	"github.com/open-wander/wander/client/allocrunner/taskrunner/changemode"
	ti "github.com/open-wander/wander/client/allocrunner/taskrunner/interfaces"
	"github.com/open-wander/wander/client/identitytoken"
	"github.com/open-wander/wander/client/vaultclient"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/nomad/structs"
	sconfig "github.com/open-wander/wander/nomad/structs/config"
)

const (
	// vaultBackoffBaseline is the baseline time for exponential backoff when
	// attempting to retrieve a Vault token
	vaultBackoffBaseline = 5 * time.Second

	// vaultBackoffLimit is the limit of the exponential backoff when attempting
	// to retrieve a Vault token
	vaultBackoffLimit = 3 * time.Minute

	// vaultTokenFile is the name of the file holding the Vault token inside the
	// task's secret directory
	vaultTokenFile = "vault_token"
)

// legacyRenewIncrement is the increment, in seconds, of the first renewal of a
// token derived by the servers. The client does not know how long the token
// took to derive, so it takes control of it soon, but not so soon that a
// Vault under load gets a burst of renewals.
const legacyRenewIncrement = 30

// identityWaitBaseline and identityWaitLimit bound the backoff while a task
// waits for a workload identity token it can log in with. The identity hook
// usually renews the token within seconds, so the wait starts short.
const (
	identityWaitBaseline = time.Second
	identityWaitLimit    = 30 * time.Second
)

// vaultRenewal says whether the hook renews a Vault token and the increment,
// in seconds, it asks for on each renewal.
type vaultRenewal struct {
	renew     bool
	increment int
}

// legacyRenewal is how the hook renews a token derived by the servers.
var legacyRenewal = vaultRenewal{renew: true, increment: legacyRenewIncrement}

type vaultTokenUpdateHandler interface {
	updatedVaultToken(token string)
}

func (tr *TaskRunner) updatedVaultToken(token string) {
	// Update the task runner and environment
	tr.setVaultToken(token)

	// Trigger update hooks with the new Vault token
	tr.triggerUpdateHooks()
}

// vaultHookConfig configures a Vault hook. A task on the identity flow sets
// identityName to its Vault identity, identityToken to read that identity's
// current token, and role to the role it logs in with; a task without
// identityName gets a token derived by the servers.
type vaultHookConfig struct {
	vaultBlock    *structs.Vault
	client        vaultclient.VaultClient
	events        ti.EventEmitter
	lifecycle     ti.TaskLifecycle
	updater       vaultTokenUpdateHandler
	logger        log.Logger
	alloc         *structs.Allocation
	task          string
	identityName  string
	identityToken func(name string) string
	role          string
}

// vaultHook gets a Vault token for a task and keeps it valid. With identityName
// set it logs in with that workload identity's token, read through
// identityToken, and role; otherwise it asks the servers to derive a token.
type vaultHook struct {
	// vaultBlock is the vault block for the task
	vaultBlock *structs.Vault

	// eventEmitter is used to emit events to the task
	eventEmitter ti.EventEmitter

	// lifecycle is used to signal, restart and kill a task
	lifecycle ti.TaskLifecycle

	// updater is used to update the Vault token
	updater vaultTokenUpdateHandler

	// client is the Vault client to retrieve and renew the Vault token
	client vaultclient.VaultClient

	// logger is used to log
	logger log.Logger

	// ctx and cancel are used to kill the long running token manager
	ctx    context.Context
	cancel context.CancelFunc

	// privateDirTokenPath is the path inside the task's private directory where
	// the Vault token is read and written.
	privateDirTokenPath string

	// secretsDirTokenPath is the path inside the task's secret directory where the
	// Vault token is written unless disabled by the task.
	secretsDirTokenPath string

	// alloc is the allocation
	alloc *structs.Allocation

	// taskName is the name of the task
	taskName string

	// firstRun stores whether it is the first run for the hook
	firstRun bool

	// future is used to wait on retrieving a Vault token
	future *tokenFuture

	identityName  string
	identityToken func(name string) string
	role          string
}

func newVaultHook(config *vaultHookConfig) *vaultHook {
	ctx, cancel := context.WithCancel(context.Background())
	h := &vaultHook{
		vaultBlock:    config.vaultBlock,
		client:        config.client,
		eventEmitter:  config.events,
		lifecycle:     config.lifecycle,
		updater:       config.updater,
		alloc:         config.alloc,
		taskName:      config.task,
		firstRun:      true,
		ctx:           ctx,
		cancel:        cancel,
		future:        newTokenFuture(),
		identityName:  config.identityName,
		identityToken: config.identityToken,
		role:          config.role,
	}
	h.logger = config.logger.Named(h.Name())
	return h
}

func (*vaultHook) Name() string {
	return "vault"
}

func (h *vaultHook) Prestart(ctx context.Context, req *interfaces.TaskPrestartRequest, resp *interfaces.TaskPrestartResponse) error {
	// If we have already run prestart before exit early. We do not use the
	// PrestartDone value because we want to recover the token on restoration.
	first := h.firstRun
	h.firstRun = false
	if !first {
		return nil
	}

	// Recover a token written before a client restart
	h.privateDirTokenPath = filepath.Join(req.TaskDir.PrivateDir, vaultTokenFile)
	h.secretsDirTokenPath = filepath.Join(req.TaskDir.SecretsDir, vaultTokenFile)
	recoveredToken, err := h.tokenFile().recover()
	if err != nil {
		return fmt.Errorf("failed to recover vault token: %w", err)
	}

	// Launch the token manager
	go h.run(recoveredToken)

	// Block until we get a token
	select {
	case <-h.future.Wait():
	case <-ctx.Done():
		return nil
	}

	h.updater.updatedVaultToken(h.future.Get())
	return nil
}

func (h *vaultHook) Stop(ctx context.Context, req *interfaces.TaskStopRequest, resp *interfaces.TaskStopResponse) error {
	// Shutdown any created manager
	h.cancel()
	return nil
}

func (h *vaultHook) Shutdown() {
	h.cancel()
}

// run should be called in a go-routine and manages the derivation, renewal and
// handling of errors with the Vault token. The optional parameter allows
// setting the initial Vault token. This is useful when the Vault token is
// recovered off disk.
func (h *vaultHook) run(token string) {
	// Helper for stopping token renewal
	stopRenewal := func() {
		if err := h.client.StopRenewToken(h.future.Get()); err != nil {
			h.logger.Warn("failed to stop token renewal", "error", err)
		}
	}

	// updatedToken lets us store state between loops. If true, a new token
	// has been retrieved and we need to apply the Vault change mode
	var updatedToken bool

	// renewFailures counts fresh tokens in a row whose renewal could not start
	renewFailures := 0

	for {
		// Check if we should exit
		if h.ctx.Err() != nil {
			stopRenewal()
			return
		}

		// Clear the token
		h.future.Clear()

		// A token recovered when the task runner is restored needs no fetch
		var renewal vaultRenewal
		fresh := token == ""
		if fresh {
			var exit bool
			token, renewal, exit = h.fetchToken()
			if exit {
				return
			}

			// Write the token to disk
			if err := h.writeToken(token); err != nil {
				errorString := "failed to write Vault token to disk"
				h.logger.Error(errorString, "error", err)
				changemode.KillFailed(h.ctx, h.lifecycle, fmt.Sprintf("Vault %v", errorString))
				return
			}
		} else {
			var ok bool
			if renewal, ok = h.recoveredRenewal(token); !ok {
				token = ""
				continue
			}
		}

		// A nil channel never delivers, so a token that is not renewed is held until the task stops
		var renewCh <-chan error
		if renewal.renew {
			ch, err := h.client.RenewToken(token, renewal.increment)
			if err != nil {
				h.logger.Error("failed to start renewal of Vault token", "error", err)
				token = ""

				// A recovered token is replaced at once; a fresh one only after a backoff
				if fresh {
					if !h.wait(helper.ExponentialBackoff(vaultBackoffBaseline, vaultBackoffLimit, renewFailures)) {
						return
					}
					renewFailures++
				}
				continue
			}
			renewFailures = 0
			renewCh = ch
		}

		// The Vault token is valid now, so set it
		h.future.Set(token)

		if updatedToken {
			if err := changemode.Apply(h.ctx, h.lifecycle, h.logger, vaultChange(h.vaultBlock)); err != nil {
				return
			}

			// We have handled it
			updatedToken = false

			// Call the handler
			h.updater.updatedVaultToken(token)
		}

		// Start watching for renewal errors
		select {
		case err := <-renewCh:
			// Clear the token
			token = ""
			h.logger.Error("failed to renew Vault token", "error", err)
			stopRenewal()
			updatedToken = true
		case <-h.ctx.Done():
			stopRenewal()
			return
		}
	}
}

// deriveVaultToken derives the Vault token using exponential backoffs. It
// returns the Vault token and whether the manager should exit.
func (h *vaultHook) deriveVaultToken() (token string, exit bool) {
	attempts := 0
	for {
		tokens, err := h.client.DeriveToken(h.alloc, []string{h.taskName})
		if err == nil {
			return tokens[h.taskName], false
		}

		// Check if this is a server side error
		if structs.IsServerSide(err) {
			h.logger.Error("failed to derive Vault token", "error", err, "server_side", true)
			changemode.KillFailed(h.ctx, h.lifecycle, fmt.Sprintf("Vault: server failed to derive vault token: %v", err))
			return "", true
		}

		// Check if we can't recover from the error
		if !structs.IsRecoverable(err) {
			h.logger.Error("failed to derive Vault token", "error", err, "recoverable", false)
			changemode.KillFailed(h.ctx, h.lifecycle, fmt.Sprintf("Vault: failed to derive vault token: %v", err))
			return "", true
		}

		// Handle the retry case
		backoff := helper.ExponentialBackoff(vaultBackoffBaseline, vaultBackoffLimit, attempts)
		h.logger.Error("failed to derive Vault token", "error", err, "recoverable", true, "backoff", backoff)

		attempts++

		// Wait till retrying
		select {
		case <-h.ctx.Done():
			return "", true
		case <-time.After(backoff):
		}
	}
}

// fetchToken gets a new Vault token: a login with the task's workload identity
// on the identity flow, otherwise a token derived by the servers. It returns
// the token, how to renew it, and whether the hook should exit.
func (h *vaultHook) fetchToken() (string, vaultRenewal, bool) {
	if h.identityName == "" {
		token, exit := h.deriveVaultToken()
		return token, legacyRenewal, exit
	}
	return h.loginWithIdentity()
}

// loginWithIdentity logs in to Vault with the task's current workload identity
// token, waiting for a usable one first and retrying while Vault is
// unavailable. A login Vault refuses kills the task. It returns the token, how
// to renew it, and whether the hook should exit.
func (h *vaultHook) loginWithIdentity() (string, vaultRenewal, bool) {
	current := func() string { return h.identityToken(h.identityName) }
	waitBackoff := func(attempt int) time.Duration {
		return helper.ExponentialBackoff(identityWaitBaseline, identityWaitLimit, attempt)
	}
	onWait := func(attempt int) {
		if attempt == 0 {
			h.eventEmitter.EmitEvent(structs.NewTaskEvent(structs.TaskHookMessage).SetDisplayMessage(
				fmt.Sprintf("Vault: waiting for a usable %s workload identity token", h.identityName)))
		}
		h.logger.Debug("waiting for a usable workload identity token", "identity", h.identityName, "attempt", attempt)
	}

	for attempt := 0; ; attempt++ {
		jwt, err := identitytoken.Wait(h.ctx, current, waitBackoff, onWait)
		if err != nil {
			return "", vaultRenewal{}, true
		}

		auth, err := h.client.LoginWithJWT(h.ctx, jwt, h.role)
		if err == nil {
			return auth.ClientToken, h.identityRenewal(auth.Renewable, time.Duration(auth.LeaseDuration)*time.Second), false
		}
		if h.ctx.Err() != nil {
			return "", vaultRenewal{}, true
		}
		if !structs.IsRecoverable(err) {
			h.logger.Error("failed to log in to Vault", "error", err, "recoverable", false)
			changemode.KillFailed(h.ctx, h.lifecycle, fmt.Sprintf("Vault: failed to log in with workload identity: %v", err))
			return "", vaultRenewal{}, true
		}

		backoff := helper.ExponentialBackoff(vaultBackoffBaseline, vaultBackoffLimit, attempt)
		h.logger.Error("failed to log in to Vault", "error", err, "recoverable", true, "backoff", backoff)
		if !h.wait(backoff) {
			return "", vaultRenewal{}, true
		}
	}
}

// recoveredRenewal decides how to renew a token recovered from disk. On the
// identity flow it asks Vault about the token, and reports false when Vault
// cannot vouch for it so the hook logs in again. A derived token is renewed as
// usual, and the renewal finds out whether it is still valid.
func (h *vaultHook) recoveredRenewal(token string) (vaultRenewal, bool) {
	if h.identityName == "" {
		return legacyRenewal, true
	}

	secret, err := h.client.LookupSelf(token)
	if err != nil || secret == nil {
		h.logger.Warn("failed to look up recovered Vault token, logging in again", "error", err)
		return vaultRenewal{}, false
	}
	renewable, err := secret.TokenIsRenewable()
	if err != nil {
		h.logger.Warn("failed to read whether recovered Vault token is renewable, logging in again", "error", err)
		return vaultRenewal{}, false
	}
	ttl, err := secret.TokenTTL()
	if err != nil {
		h.logger.Warn("failed to read ttl of recovered Vault token, logging in again", "error", err)
		return vaultRenewal{}, false
	}
	return h.identityRenewal(renewable, ttl), true
}

// identityRenewal decides whether to renew a token from a workload identity
// login. It is renewed with an increment of 0, so Vault applies the role's own
// ttl, unless it cannot be renewed, has no lease, or the task lets it expire.
func (h *vaultHook) identityRenewal(renewable bool, ttl time.Duration) vaultRenewal {
	return vaultRenewal{renew: renewable && ttl > 0 && !h.vaultBlock.AllowTokenExpiration}
}

// wait sleeps for d and reports whether the hook is still running afterwards.
func (h *vaultHook) wait(d time.Duration) bool {
	timer, stop := helper.NewSafeTimer(d)
	defer stop()
	select {
	case <-h.ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// vaultLoginRole returns the role a task logs in to Vault with: its vault
// block's role, or else the client's create_from_role. An empty role lets
// Vault use the auth method's default role.
func vaultLoginRole(vault *structs.Vault, cfg *sconfig.VaultConfig) string {
	if vault.Role != "" || cfg == nil {
		return vault.Role
	}
	return cfg.Role
}

// vaultChange maps the task's Vault change_mode to what happens to the task when
// its token is replaced. Noop maps to no change at all.
func vaultChange(v *structs.Vault) changemode.Change {
	c := changemode.Change{Source: "Vault", Message: "Vault: new Vault token acquired"}
	switch v.ChangeMode {
	case structs.VaultChangeModeRestart:
		c.Restart = true
	case structs.VaultChangeModeSignal:
		c.Signals = []string{v.ChangeSignal}
	}
	return c
}

// tokenFile names the task's two copies of the Vault token. Prestart sets the
// paths once the task directory is known.
func (h *vaultHook) tokenFile() secretTokenFile {
	return secretTokenFile{privatePath: h.privateDirTokenPath, secretsPath: h.secretsDirTokenPath}
}

// writeToken writes the token to the private directory, and to the secrets
// directory unless the task's vault block sets disable_file.
func (h *vaultHook) writeToken(token string) error {
	return h.tokenFile().write(token, !h.vaultBlock.DisableFile)
}

// tokenFuture stores the Vault token and allows consumers to block till a valid
// token exists
type tokenFuture struct {
	waiting []chan struct{}
	token   string
	set     bool
	m       sync.Mutex
}

// newTokenFuture returns a new token future without any token set
func newTokenFuture() *tokenFuture {
	return &tokenFuture{}
}

// Wait returns a channel that can be waited on. When this channel unblocks, a
// valid token will be available via the Get method
func (f *tokenFuture) Wait() <-chan struct{} {
	f.m.Lock()
	defer f.m.Unlock()

	c := make(chan struct{})
	if f.set {
		close(c)
		return c
	}

	f.waiting = append(f.waiting, c)
	return c
}

// Set sets the token value and unblocks any caller of Wait
func (f *tokenFuture) Set(token string) *tokenFuture {
	f.m.Lock()
	defer f.m.Unlock()

	f.set = true
	f.token = token
	for _, w := range f.waiting {
		close(w)
	}
	f.waiting = nil
	return f
}

// Clear clears the set vault token.
func (f *tokenFuture) Clear() *tokenFuture {
	f.m.Lock()
	defer f.m.Unlock()

	f.token = ""
	f.set = false
	return f
}

// Get returns the set Vault token
func (f *tokenFuture) Get() string {
	f.m.Lock()
	defer f.m.Unlock()
	return f.token
}
