// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secrets Hook
//
// Project: Wander
//
// Fetches the task's secrets before its volumes are mounted and its artifacts
// downloaded, and gives the values to the task environment, so that
// ${secret.<name>.<key>} can be used in the task's env, driver config,
// artifacts, services and volume mounts. It keeps the Vault leases of dynamic
// secrets alive while the task holds them, and revokes them once it is done.
// -------------------------------------------------------------------------------

package taskrunner

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	ti "github.com/open-wander/wander/client/allocrunner/taskrunner/interfaces"
	"github.com/open-wander/wander/client/allocrunner/taskrunner/secrets"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/client/execplugin"
	"github.com/open-wander/wander/client/identitytoken"
	"github.com/open-wander/wander/client/secretsplugin"
	"github.com/open-wander/wander/client/taskenv"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/nomad/structs"
)

// The hook state holds lease IDs, never values: those behind the current
// values, and those of the credentials a task restored while running still
// holds.
const (
	secretsStateLeases = "leases"
	secretsStateHeld   = "held"
)

// revokeTimeout bounds revoking leases, which goes on after the task's own
// context has ended.
const revokeTimeout = 30 * time.Second

// secretsHook fetches the task's secrets once per client process. A task
// restart keeps the values, except those whose Vault lease has run out, which
// it fetches again. The hook is never marked done, so after a client restart
// it fetches the secrets again while the running task carries on with the
// credentials it started with, whose leases it renews until the task exits.
type secretsHook struct {
	clientConfig   *config.Config
	events         ti.EventEmitter
	envBuilder     *taskenv.Builder
	logger         hclog.Logger
	jobID          string
	nomadNamespace string
	vaultNamespace string
	running        func() bool

	mu         sync.Mutex
	vaultToken string
	nomadToken string
	inflight   *secretsFetch
	values     map[string]map[string]string
	leases     *secrets.Leases
	current    map[string]secrets.Lease
	held       []string
	expired    map[string]bool
	restored   bool
}

// secretsFetch is a fetch in progress: the tokens it reads with, and how to
// cancel it when they change.
type secretsFetch struct {
	vaultToken string
	nomadToken string
	cancel     context.CancelFunc
}

func newSecretsHook(tr *TaskRunner) *secretsHook {
	h := &secretsHook{
		clientConfig:   tr.clientConfig,
		events:         tr,
		envBuilder:     tr.envBuilder,
		logger:         tr.logger.Named("secrets"),
		jobID:          tr.alloc.Job.ID,
		nomadNamespace: tr.alloc.Job.Namespace,
		running:        func() bool { return tr.getDriverHandle() != nil },
	}
	if v := tr.Task().Vault; v != nil {
		h.vaultNamespace = v.Namespace
	}
	return h
}

func (*secretsHook) Name() string {
	return "secrets"
}

// Prestart fetches the secrets the task does not hold yet, and those whose
// lease has run out: all of them on the task's first start, and on a later
// start only those. A task restored while running keeps running when the
// fetch fails, and the fetch is retried. When the task is stopped during the
// wait it returns without an error, as the vault and template hooks do.
func (h *secretsHook) Prestart(ctx context.Context, req *interfaces.TaskPrestartRequest, resp *interfaces.TaskPrestartResponse) error {
	h.mu.Lock()
	if h.vaultToken == "" && h.nomadToken == "" {
		h.vaultToken, h.nomadToken = req.VaultToken, req.NomadToken
	}
	list := slices.DeleteFunc(slices.Clone(req.Task.Secrets), func(s *structs.Secret) bool {
		_, held := h.values[s.Name]
		return held && !h.expired[s.Name]
	})
	h.mu.Unlock()

	if len(list) > 0 {
		running := h.running != nil && h.running()
		if err := h.fetchAll(ctx, running, list); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		h.mu.Lock()
		restore := !h.restored
		h.restored = true
		h.mu.Unlock()
		if restore {
			h.restore(ctx, running, req.PreviousState)
		}
	}
	resp.State = h.state()
	return nil
}

// fetchAll fetches the secrets in list. It looks up their plugins, then
// fetches the built-in providers' secrets, waiting while any is missing, and
// then each plugin secret in the task's order, as Nomad 2.1.1 does. A plugin
// secret's env can therefore use the built-in secrets and the plugin secrets
// before it. Each step keeps what it fetched, so a task that fails part of
// the way fetches only the rest on its next start.
func (h *secretsHook) fetchAll(ctx context.Context, running bool, list []*structs.Secret) error {
	builtIn, plugin := secrets.Split(list)

	var plugins map[string]execplugin.Candidate
	if len(plugin) > 0 {
		dir := ""
		if h.clientConfig.CommonPluginDir != "" {
			dir = config.SecretsPluginDir(h.clientConfig.CommonPluginDir)
		}
		err := h.attempt(ctx, running, func() (err error) {
			plugins, err = secrets.LookupPlugins(dir, plugin)
			return err
		})
		if err != nil {
			return err
		}
	}

	if len(builtIn) > 0 {
		var values map[string]map[string]string
		var leases []secrets.Lease
		err := h.attempt(ctx, running, func() (err error) {
			values, leases, err = h.fetch(ctx, builtIn)
			return err
		})
		if err != nil {
			return err
		}
		h.store(values, leases)
	}

	for _, s := range plugin {
		env, dropped := secretsplugin.SafeEnv(h.interpolate(s.Env))
		if len(dropped) > 0 {
			msg := fmt.Sprintf("secrets: secret %q: env %s not given to the plugin", s.Name, strings.Join(dropped, ", "))
			h.events.EmitEvent(structs.NewTaskEvent(structs.TaskHookMessage).SetMessage(msg))
			h.logger.Warn("dropped plugin env that could run other code", "secret", s.Name, "env", dropped)
		}
		fr := secretsplugin.FetchRequest{
			Path:      s.Path,
			JobID:     h.jobID,
			Namespace: h.nomadNamespace,
			Env:       env,
		}
		h.mu.Lock()
		known := knownValues(h.values, fr.Env)
		h.mu.Unlock()
		var v map[string]string
		err := h.attempt(ctx, running, func() (err error) {
			v, err = secrets.FetchPlugin(ctx, plugins[s.Provider], s, fr, known)
			return err
		})
		if err != nil {
			return err
		}
		h.store(map[string]map[string]string{s.Name: v}, nil)
	}
	return nil
}

// attempt runs fn once for a task that is starting, whose failure fails the
// task. For a task restored while running it retries fn with a backoff until
// it succeeds or the task stops, so that a secret that cannot be read or a
// plugin that is down for a while does not kill a task that is already
// running. The first failure in a run of failures is a task event.
func (h *secretsHook) attempt(ctx context.Context, running bool, fn func() error) error {
	for i := 0; ; i++ {
		err := fn()
		if err == nil || !running || ctx.Err() != nil {
			return err
		}
		if i == 0 {
			h.events.EmitEvent(structs.NewTaskEvent(structs.TaskHookMessage).SetMessage("secrets: " + err.Error()))
		}
		h.logger.Warn("failed to fetch secrets for a running task, retrying", "error", err)
		if !helper.SleepContext(ctx, identitytoken.RetryBackoff(i)) {
			return ctx.Err()
		}
	}
}

// fetch reads the built-in providers' secrets with the task's latest tokens.
// A new token cancels a fetch that is still waiting, which then starts again
// with it, so a secret that appears after the old token expired can still be
// read. The leases taken by a fetch that does not finish are revoked.
func (h *secretsHook) fetch(ctx context.Context, list []*structs.Secret) (map[string]map[string]string, []secrets.Lease, error) {
	for {
		fctx, cancel := context.WithCancel(ctx)
		h.mu.Lock()
		cfg := &secrets.Config{
			ClientConfig:   h.clientConfig,
			Events:         h.events,
			VaultToken:     h.vaultToken,
			VaultNamespace: h.vaultNamespace,
			NomadToken:     h.nomadToken,
			NomadNamespace: h.nomadNamespace,
		}
		h.inflight = &secretsFetch{vaultToken: cfg.VaultToken, nomadToken: cfg.NomadToken, cancel: cancel}
		h.mu.Unlock()

		values, leases, err := secrets.Fetch(fctx, cfg, list)
		restart := err != nil && ctx.Err() == nil && fctx.Err() != nil
		h.mu.Lock()
		h.inflight = nil
		h.mu.Unlock()
		cancel()
		if err == nil {
			return values, leases, nil
		}
		h.revoke(ctx, leaseIDs(leases))
		if !restart {
			return nil, nil, err
		}
	}
}

// store keeps the values just fetched in place of those of the same secrets,
// gives all of them to the task environment, and starts renewing the new
// leases.
func (h *secretsHook) store(values map[string]map[string]string, leases []secrets.Lease) {
	h.mu.Lock()
	if h.values == nil {
		h.values = make(map[string]map[string]string, len(values))
	}
	if h.current == nil {
		h.current = make(map[string]secrets.Lease)
	}
	if h.expired == nil {
		h.expired = make(map[string]bool)
	}
	for name, v := range values {
		h.values[name] = v
		delete(h.expired, name)
	}
	for _, l := range leases {
		h.current[l.ID] = l
	}
	h.envBuilder.SetSecrets(h.values)
	h.mu.Unlock()

	if len(leases) == 0 {
		return
	}
	if mgr := h.leaseManager(); mgr != nil {
		for _, l := range leases {
			mgr.Renew(l)
		}
	}
}

// restore deals with the leases an earlier client process saved. A task
// restored while running still holds those credentials, so their leases are
// renewed until it exits. Otherwise the task starts with the values just
// fetched, and the old leases are revoked.
func (h *secretsHook) restore(ctx context.Context, running bool, previous map[string]string) {
	ids := append(splitLeases(previous[secretsStateLeases]), splitLeases(previous[secretsStateHeld])...)
	if len(ids) == 0 {
		return
	}
	if !running {
		h.revoke(ctx, ids)
		return
	}
	h.mu.Lock()
	h.held = ids
	h.mu.Unlock()
	if mgr := h.leaseManager(); mgr != nil {
		for _, id := range ids {
			mgr.Renew(secrets.Lease{ID: id})
		}
	}
}

// state is the hook state saved with the task, so that a later client
// process can renew or revoke the task's leases.
func (h *secretsHook) state() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := make(map[string]string)
	if len(h.current) > 0 {
		st[secretsStateLeases] = strings.Join(slices.Sorted(maps.Keys(h.current)), ",")
	}
	if len(h.held) > 0 {
		st[secretsStateHeld] = strings.Join(h.held, ",")
	}
	if len(st) == 0 {
		return nil
	}
	return st
}

// leaseEnded is called when a lease can no longer be renewed. A secret behind
// the current values is fetched again at the task's next start. Either way
// the task gets an event, since the credentials it holds stop working soon.
func (h *secretsHook) leaseEnded(l secrets.Lease, err error) {
	h.mu.Lock()
	cur, current := h.current[l.ID]
	delete(h.current, l.ID)
	for _, name := range cur.Secrets {
		h.expired[name] = true
	}
	h.mu.Unlock()

	msg := fmt.Sprintf("secrets: Vault lease %s, which the running task holds, can no longer be renewed", l.ID)
	if current {
		names := make([]string, 0, len(cur.Secrets))
		for _, n := range cur.Secrets {
			names = append(names, fmt.Sprintf("%q", n))
		}
		msg = fmt.Sprintf("secrets: the Vault lease of secret %s can no longer be renewed, so the next task start fetches it again", strings.Join(names, ", "))
	}
	if err != nil {
		msg += ": " + err.Error()
	}
	h.logger.Warn(msg)
	h.events.EmitEvent(structs.NewTaskEvent(structs.TaskHookMessage).SetMessage(msg))
}

// Exited revokes the leases of the credentials a restored task was still
// running with, since its next start uses the values fetched since.
func (h *secretsHook) Exited(ctx context.Context, _ *interfaces.TaskExitedRequest, _ *interfaces.TaskExitedResponse) error {
	h.mu.Lock()
	held := h.held
	h.held = nil
	h.mu.Unlock()
	h.revoke(ctx, held)
	return nil
}

// Stop revokes every lease the task holds, since it will not run again. Until
// the saved hook state has been restored, its leases are revoked too, which
// covers a task that a client restart found already stopped.
func (h *secretsHook) Stop(ctx context.Context, req *interfaces.TaskStopRequest, _ *interfaces.TaskStopResponse) error {
	h.mu.Lock()
	ids := append(slices.Collect(maps.Keys(h.current)), h.held...)
	if !h.restored {
		ids = append(ids, splitLeases(req.ExistingState[secretsStateLeases])...)
		ids = append(ids, splitLeases(req.ExistingState[secretsStateHeld])...)
	}
	h.current, h.held = nil, nil
	h.mu.Unlock()

	slices.Sort(ids)
	h.revoke(ctx, slices.Compact(ids))
	h.Shutdown()
	return nil
}

// Shutdown stops renewing the leases without revoking them, for a client that
// shuts down while the task keeps running. The next client process renews
// them again from the saved hook state.
func (h *secretsHook) Shutdown() {
	h.mu.Lock()
	mgr := h.leases
	h.mu.Unlock()
	if mgr != nil {
		mgr.Stop()
	}
}

// Update keeps the task's latest tokens. A fetch still waiting with an older
// token starts again with the new one, and lease renewal moves to the new
// Vault token.
func (h *secretsHook) Update(_ context.Context, req *interfaces.TaskUpdateRequest, _ *interfaces.TaskUpdateResponse) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.vaultToken, h.nomadToken = req.VaultToken, req.NomadToken
	if f := h.inflight; f != nil && (f.vaultToken != req.VaultToken || f.nomadToken != req.NomadToken) {
		f.cancel()
	}
	if h.leases != nil && req.VaultToken != "" {
		h.leases.SetToken(req.VaultToken)
	}
	return nil
}

// leaseManager returns the task's lease renewal, set up on first use with the
// task's latest Vault token, or nil when there is no token to use.
func (h *secretsHook) leaseManager() *secrets.Leases {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.leases != nil || h.vaultToken == "" {
		return h.leases
	}
	l, err := secrets.NewLeases(h.clientConfig, h.vaultNamespace, h.vaultToken, h.logger, h.leaseEnded)
	if err != nil {
		h.logger.Warn("failed to set up Vault lease renewal", "error", err)
		return nil
	}
	h.leases = l
	return l
}

// revoke revokes leases with the task's Vault token. It carries on when ctx
// is cancelled, since a stopping task's leases still need revoking.
func (h *secretsHook) revoke(ctx context.Context, ids []string) {
	if len(ids) == 0 {
		return
	}
	mgr := h.leaseManager()
	if mgr == nil {
		h.logger.Warn("no Vault token to revoke leases with, they end at their TTL", "leases", len(ids))
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	mgr.Revoke(rctx, ids)
}

// interpolate resolves a plugin secret's env with the task environment and
// the secrets fetched so far. References to secrets not yet fetched stay
// literal.
func (h *secretsHook) interpolate(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	taskEnv := h.envBuilder.Build()
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = taskEnv.ReplaceEnvAndSecrets(v)
	}
	return out
}

// knownValues returns every secret value fetched so far and the values of a
// plugin secret's env, which can hold secrets of their own.
func knownValues(values map[string]map[string]string, env map[string]string) []string {
	known := slices.Collect(maps.Values(env))
	for _, v := range values {
		known = slices.AppendSeq(known, maps.Values(v))
	}
	return known
}

// leaseIDs returns the IDs of leases.
func leaseIDs(leases []secrets.Lease) []string {
	ids := make([]string, 0, len(leases))
	for _, l := range leases {
		ids = append(ids, l.ID)
	}
	return ids
}

// splitLeases returns the lease IDs saved in one hook state entry.
func splitLeases(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}
