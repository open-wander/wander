// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	log "github.com/hashicorp/go-hclog"

	"github.com/open-wander/wander/client/allocdir"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	"github.com/open-wander/wander/client/allocrunner/taskrunner/changemode"
	ti "github.com/open-wander/wander/client/allocrunner/taskrunner/interfaces"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/helper/users"
	"github.com/open-wander/wander/nomad/structs"
)

// identityHook sets the task runner's Nomad workload identity token
// based on the signed identity stored on the Allocation

const (
	// wiTokenFile is the name of the file holding the Nomad token inside the
	// task's secret directory
	wiTokenFile = "nomad_token"
)

// The file and env var names of named identity tokens match the reference
// binary's, so job files and tasks written for it work unchanged.
const (
	namedIdentityFileFmt = "nomad_%s.jwt"
	namedIdentityEnvFmt  = "NOMAD_TOKEN_%s"
)

// A failed renewal that can be retried waits the same as a failed Vault token
// derive: 5 seconds, four times longer each retry, up to 3 minutes.
const (
	identityRenewBackoffBaseline = 5 * time.Second
	identityRenewBackoffLimit    = 3 * time.Minute
)

type identityHook struct {
	tr           *TaskRunner
	lifecycle    ti.TaskLifecycle
	logger       log.Logger
	taskName     string
	lock         sync.Mutex
	taskDir      *allocdir.TaskDir
	named        map[string]string
	renewAt      map[string]time.Time
	renewBackoff time.Duration
	stopRenewal  context.CancelFunc
}

func newIdentityHook(tr *TaskRunner, logger log.Logger) *identityHook {
	h := &identityHook{
		tr:           tr,
		lifecycle:    tr,
		taskName:     tr.taskName,
		named:        make(map[string]string),
		renewAt:      make(map[string]time.Time),
		renewBackoff: identityRenewBackoffBaseline,
	}
	h.logger = logger.Named(h.Name())
	return h
}

func (*identityHook) Name() string {
	return "identity"
}

func (h *identityHook) Prestart(ctx context.Context, req *interfaces.TaskPrestartRequest, resp *interfaces.TaskPrestartResponse) error {
	h.lock.Lock()
	defer h.lock.Unlock()
	h.taskDir = req.TaskDir

	alloc, task := h.tr.Alloc(), h.tr.Task()
	if err := h.setToken(alloc, task); err != nil {
		return err
	}
	// Renewed tokens live only in the hook's saved state, so they come back from it first
	for _, wi := range task.Identities {
		h.accept(wi, req.PreviousState[wi.Name])
	}
	env, err := h.setNamedTokens(alloc, task)
	if err != nil {
		return err
	}
	resp.Env = env
	resp.State = maps.Clone(h.named)

	// Renewal starts once, and only when some identity has a token to renew
	if h.stopRenewal == nil && len(h.renewAt) > 0 && h.tr.renewIdentities != nil {
		ctx, cancel := context.WithCancel(context.Background())
		h.stopRenewal = cancel
		go h.renewLoop(ctx)
	}
	return nil
}

// Update delivers named identity tokens from an alloc update that expire later
// than the ones the task has, then applies each changed identity's change mode.
func (h *identityHook) Update(ctx context.Context, req *interfaces.TaskUpdateRequest, _ *interfaces.TaskUpdateResponse) error {
	return h.deliver(ctx, req.Alloc.SignedNamedIdentities[h.taskName])
}

// Stop ends identity renewal once the task has exited and will not start
// again.
func (h *identityHook) Stop(_ context.Context, _ *interfaces.TaskStopRequest, _ *interfaces.TaskStopResponse) error {
	h.lock.Lock()
	defer h.lock.Unlock()
	if h.stopRenewal != nil {
		h.stopRenewal()
	}
	return nil
}

// Shutdown ends identity renewal when the client shuts down and leaves the
// task running. The next client to run the task restarts renewal on restore.
func (h *identityHook) Shutdown() {
	_ = h.Stop(context.Background(), nil, nil)
}

// renewLoop renews the named identity tokens that have a TTL as each one's
// renewal time comes. It retries a recoverable failure with backoff, and ends
// when ctx does or a renewal fails for good.
func (h *identityHook) renewLoop(ctx context.Context) {
	timer, stop := helper.NewStoppedTimer()
	defer stop()

	attempt := 0
	for {
		wait := h.untilNextRenewal()
		if attempt > 0 {
			wait = helper.ExponentialBackoff(h.renewBackoff, identityRenewBackoffLimit, attempt-1)
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		refs := h.dueRenewals()
		if len(refs) == 0 {
			continue
		}
		renewed, err := h.tr.renewIdentities(h.tr.Alloc(), refs)
		switch {
		case err == nil:
			if err := h.deliver(ctx, h.renewedTokens(renewed)); err != nil {
				h.logger.Error("failed to deliver renewed identity tokens", "error", err)
			}
			if len(h.dueRenewals()) == 0 {
				attempt = 0
				continue
			}
			// Tokens due again at once, as under clock skew, back off instead of spinning
			h.logger.Warn("renewed identity tokens are already due for renewal", "attempt", attempt)
			attempt++
		case structs.IsRecoverable(err):
			h.logger.Warn("failed to renew identity tokens, retrying", "attempt", attempt, "error", err)
			attempt++
		default:
			h.logger.Error("failed to renew identity tokens, renewal stopped", "error", err)
			return
		}
	}
}

// untilNextRenewal returns how long until the earliest renewal time. The loop
// only runs while at least one is set.
func (h *identityHook) untilNextRenewal() time.Duration {
	h.lock.Lock()
	defer h.lock.Unlock()
	var next time.Time
	for _, at := range h.renewAt {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return time.Until(next)
}

// dueRenewals returns the named identities whose renewal time has come, as the
// refs a renewal request names.
func (h *identityHook) dueRenewals() []*structs.WorkloadIdentityRef {
	h.lock.Lock()
	defer h.lock.Unlock()
	now := time.Now()
	var refs []*structs.WorkloadIdentityRef
	for name, at := range h.renewAt {
		if !at.After(now) {
			refs = append(refs, &structs.WorkloadIdentityRef{TaskName: h.taskName, IdentityName: name})
		}
	}
	return refs
}

// renewedTokens returns this task's tokens from a renewal reply, keyed by
// identity name.
func (h *identityHook) renewedTokens(renewed []*structs.SignedWorkloadIdentity) map[string]string {
	tokens := make(map[string]string, len(renewed))
	for _, s := range renewed {
		if s.TaskName == h.taskName {
			tokens[s.IdentityName] = s.Token
		}
	}
	return tokens
}

// deliver accepts the tokens that expire later than their identities' current
// ones, then applies the change modes of the identities that changed while the
// task is running.
func (h *identityHook) deliver(ctx context.Context, tokens map[string]string) error {
	change, err := h.acceptTokens(tokens)
	if err != nil || change == nil || !h.lifecycle.IsRunning() {
		return err
	}
	// Apply runs without the hook lock held, since a restart runs Prestart again
	return changemode.Apply(ctx, h.lifecycle, h.logger, *change)
}

// acceptTokens accepts the tokens that expire later than their identities'
// current ones, rewrites the changed files and the env, and returns the change
// to apply, or nil when nothing changed or Prestart has not run yet.
func (h *identityHook) acceptTokens(tokens map[string]string) (*changemode.Change, error) {
	h.lock.Lock()
	defer h.lock.Unlock()
	if h.taskDir == nil {
		return nil, nil
	}

	task := h.tr.Task()
	var changed []*structs.WorkloadIdentity
	for _, wi := range task.Identities {
		if !h.accept(wi, tokens[wi.Name]) {
			continue
		}
		if err := h.writeNamedToken(wi, task.User); err != nil {
			return nil, err
		}
		changed = append(changed, wi)
	}
	if len(changed) == 0 {
		return nil, nil
	}
	h.tr.envBuilder.SetHookEnv(h.Name(), h.namedEnv(task))

	// A client that loses these renews through the servers, so a failed save is only logged
	if err := h.tr.setHookData(h.Name(), maps.Clone(h.named)); err != nil {
		h.logger.Warn("failed to save renewed identity tokens", "error", err)
	}

	change := changemode.Change{Source: "Identity", Message: "Identity: new workload identity token acquired"}
	for _, wi := range changed {
		switch wi.ChangeMode {
		case structs.ChangeModeRestart:
			change.Restart = true
		case structs.ChangeModeSignal:
			if !slices.Contains(change.Signals, wi.ChangeSignal) {
				change.Signals = append(change.Signals, wi.ChangeSignal)
			}
		}
	}
	return &change, nil
}

// setToken adds the Nomad token to the task's environment and writes it to a
// file if requested by the jobsepc.
func (h *identityHook) setToken(alloc *structs.Allocation, task *structs.Task) error {
	token := alloc.SignedIdentities[h.taskName]
	if token == "" {
		return nil
	}

	h.tr.setNomadToken(token)

	if id := task.Identity; id != nil && id.File {
		return h.writeToken(h.tokenPath(id, wiTokenFile), token, task.User)
	}
	return nil
}

// setNamedTokens accepts the alloc's named identity tokens that expire later
// than the ones the hook holds, writes each current token to its file when the
// identity asks for one, and returns the env vars of those that ask for env.
func (h *identityHook) setNamedTokens(alloc *structs.Allocation, task *structs.Task) (map[string]string, error) {
	tokens := alloc.SignedNamedIdentities[h.taskName]
	for _, wi := range task.Identities {
		h.accept(wi, tokens[wi.Name])
		if err := h.writeNamedToken(wi, task.User); err != nil {
			return nil, err
		}
	}
	return h.namedEnv(task), nil
}

// accept makes token the named identity's current token when the identity has
// none yet or token expires later, and reports whether it did. For an identity
// with a TTL it also sets when to renew the token.
func (h *identityHook) accept(wi *structs.WorkloadIdentity, token string) bool {
	current, ok := h.named[wi.Name]
	if token == "" || token == current || (ok && !tokenExpiry(token).After(tokenExpiry(current))) {
		return false
	}
	h.named[wi.Name] = token
	if wi.TTL > 0 {
		h.renewAt[wi.Name] = time.Now().Add(helper.RenewalTime(rand.Intn, time.Until(tokenExpiry(token))))
	}
	return true
}

// writeNamedToken writes a named identity's current token to its file when the
// identity asks for one.
func (h *identityHook) writeNamedToken(wi *structs.WorkloadIdentity, user string) error {
	token := h.named[wi.Name]
	if token == "" || !wi.File {
		return nil
	}
	return h.writeToken(h.tokenPath(wi, fmt.Sprintf(namedIdentityFileFmt, wi.Name)), token, user)
}

// namedEnv returns the env vars that carry the current tokens of the named
// identities that ask for env.
func (h *identityHook) namedEnv(task *structs.Task) map[string]string {
	env := make(map[string]string)
	for _, wi := range task.Identities {
		if token := h.named[wi.Name]; wi.Env && token != "" {
			env[fmt.Sprintf(namedIdentityEnvFmt, helper.CleanEnvVar(wi.Name, '_'))] = token
		}
	}
	return env
}

// tokenExpiry reads a token's expiry without verifying it, which is safe for
// tokens the servers handed this client. It returns the zero time when the
// token has no expiry or can't be read.
func tokenExpiry(token string) time.Time {
	claims := &jwt.RegisteredClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil || claims.ExpiresAt == nil {
		return time.Time{}
	}
	return claims.ExpiresAt.Time
}

// tokenPath returns where an identity's token file goes: its filepath inside
// the task directory when set, otherwise name in the secrets directory.
func (h *identityHook) tokenPath(wi *structs.WorkloadIdentity, name string) string {
	if wi.Filepath != "" {
		return filepath.Join(h.taskDir.Dir, wi.Filepath)
	}
	return filepath.Join(h.taskDir.SecretsDir, name)
}

// writeToken replaces the token file at path atomically, owned by and readable
// only by user when the client can change ownership. The write goes through a
// root on the task directory, so a symlink the task plants along path cannot
// send it outside the task, not even into a sibling task or the shared alloc/.
func (h *identityHook) writeToken(path, token, user string) error {
	name, err := filepath.Rel(h.taskDir.Dir, path)
	if err != nil || !filepath.IsLocal(name) {
		return fmt.Errorf("failed to write nomad token: %q is outside the task directory", path)
	}
	root, err := os.OpenRoot(h.taskDir.Dir)
	if err != nil {
		return fmt.Errorf("failed to write nomad token: %w", err)
	}
	defer func() { _ = root.Close() }()

	if err := users.WriteFileInRootFor(root, name, []byte(token), user); err != nil {
		return fmt.Errorf("failed to write nomad token: %w", err)
	}
	return nil
}
