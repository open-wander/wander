// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Consul Login Hook
//
// Project: Wander
//
// Logs an allocation's tasks and services in to Consul with their workload
// identities before any service registers or task starts, once per
// allocation, and logs every token out once the allocation has stopped. The
// tokens are saved in the client state, so a restarted client checks them with
// Consul instead of logging in again.
// -------------------------------------------------------------------------------

package allocrunner

import (
	"context"
	"fmt"
	"time"

	log "github.com/hashicorp/go-hclog"

	arstate "github.com/open-wander/wander/client/allocrunner/state"
	"github.com/open-wander/wander/client/consul"
	"github.com/open-wander/wander/client/identitylogin"
	"github.com/open-wander/wander/client/identitytoken"
	cstate "github.com/open-wander/wander/client/state"
	cstructs "github.com/open-wander/wander/client/structs"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// consulLogoutTimeout bounds the logouts of a stopped allocation, so an
// unreachable Consul cannot hold up its cleanup.
const consulLogoutTimeout = 30 * time.Second

// consulLoginHookConfig is what the login hook needs from the alloc runner.
// emit sends an event to one of the allocation's tasks.
type consulLoginHookConfig struct {
	alloc     func() *structs.Allocation
	logins    *consul.Logins
	consul    *config.ConsulConfig
	nodeID    string
	renew     identitytoken.RenewFunc
	resources *cstructs.AllocHookResources
	stateDB   cstate.StateDB
	emit      func(task string, event *structs.TaskEvent)
	logger    log.Logger
}

// consulLoginHook logs the allocation's tasks and services in to Consul. It
// runs before the group services hook, which registers with the tokens.
type consulLoginHook struct {
	consulLoginHookConfig
	backoff func(attempt int) time.Duration
	ctx     context.Context
	cancel  context.CancelFunc
}

// consulWorkload is a task or service that logs in to Consul: its owner and
// identity, how it logs in, and the tasks its events go to.
type consulWorkload struct {
	owner       structs.WorkloadIdentityOwner
	identity    *structs.WorkloadIdentity
	authMethod  string
	requestedBy string
	tasks       []string
}

func newConsulLoginHook(cfg consulLoginHookConfig) *consulLoginHook {
	ctx, cancel := context.WithCancel(context.Background())
	cfg.logger = cfg.logger.Named("consul_login")
	return &consulLoginHook{consulLoginHookConfig: cfg, backoff: identitytoken.RetryBackoff, ctx: ctx, cancel: cancel}
}

func (*consulLoginHook) Name() string {
	return "consul_login"
}

// Prerun logs in every task and service with a signed Consul identity, and
// reuses a saved token Consul still holds. A refused service login fails the
// allocation; a refused task login is left for that task to fail on.
func (h *consulLoginHook) Prerun() error {
	if h.logins == nil {
		return nil
	}
	alloc := h.alloc()
	workloads := h.workloads(alloc)
	if len(workloads) == 0 {
		return nil
	}

	saved, err := h.stateDB.GetAllocConsulTokens(alloc.ID)
	if err != nil {
		return fmt.Errorf("failed to read saved Consul tokens: %w", err)
	}
	if saved == nil {
		saved = &arstate.ConsulTokens{}
	}
	for _, w := range workloads {
		if token := savedToken(saved, w.owner); token != nil && h.keep(token) {
			h.resources.SetConsulLogin(w.owner, cstructs.ConsulLogin{Token: token.Secret})
			continue
		}
		result, err := h.login(alloc, w)
		switch {
		case h.ctx.Err() != nil:
			return h.ctx.Err()
		case err != nil && w.owner.Kind == structs.WorkloadIdentityOwnerService:
			return fmt.Errorf("Consul login for service %q refused: %w", w.identity.ServiceName, err)
		case err != nil:
			h.resources.SetConsulLogin(w.owner, cstructs.ConsulLogin{Err: err})
			continue
		}
		saved = withToken(saved, &arstate.ConsulToken{Owner: w.owner, Accessor: result.Accessor, Secret: result.Token})
		if err := h.stateDB.PutAllocConsulTokens(alloc.ID, saved); err != nil {
			return fmt.Errorf("failed to save Consul token: %w", err)
		}
		h.resources.SetConsulLogin(w.owner, cstructs.ConsulLogin{Token: result.Token})
	}
	return nil
}

// PreKill stops a login still waiting, since the allocation is stopping.
func (h *consulLoginHook) PreKill() {
	h.cancel()
}

// Shutdown stops a login still waiting when the client shuts down.
func (h *consulLoginHook) Shutdown() {
	h.cancel()
}

// workloads lists the group's tasks and services that log in to Consul: those
// the allocation holds a signed Consul identity token for. A group service's
// events go to every task in the group.
func (h *consulLoginHook) workloads(alloc *structs.Allocation) []consulWorkload {
	tg := alloc.Job.LookupTaskGroup(alloc.TaskGroup)
	if tg == nil {
		return nil
	}
	signed := func(owner structs.WorkloadIdentityOwner, wi *structs.WorkloadIdentity) bool {
		return wi != nil && alloc.NamedIdentityToken(structs.WorkloadIdentityRef{Owner: owner, IdentityName: wi.Name}) != ""
	}

	var workloads []consulWorkload
	var all []string
	for _, task := range tg.Tasks {
		all = append(all, task.Name)
		owner := structs.TaskIdentityOwner(task.Name)
		if wi := task.GetIdentity(structs.ConsulTaskIdentityName); signed(owner, wi) {
			workloads = append(workloads, consulWorkload{owner, wi, h.consul.TaskAuthMethod, "nomad_task_" + task.Name, []string{task.Name}})
		}
	}
	for task, service := range tg.AllServices() {
		owner := structs.ServiceIdentityOwner(task, service)
		if !signed(owner, service.Identity) {
			continue
		}
		tasks := all
		if task != nil {
			tasks = []string{task.Name}
		}
		workloads = append(workloads, consulWorkload{owner, service.Identity, h.consul.ServiceAuthMethod, "nomad_service_" + service.Identity.ServiceName, tasks})
	}
	return workloads
}

// keep reports whether a saved token can be used again: Consul still holds it,
// or Consul cannot be reached to say. A token Consul no longer holds means a
// new login.
func (h *consulLoginHook) keep(token *arstate.ConsulToken) bool {
	err := h.logins.Check(h.ctx, token.Secret)
	switch {
	case err == nil:
		return true
	case structs.IsRecoverable(err):
		h.logger.Warn("could not check saved Consul token, keeping it", "owner", token.Owner.String(), "accessor", token.Accessor, "error", err)
		return true
	default:
		h.logger.Info("Consul no longer holds saved token, logging in again", "owner", token.Owner.String(), "accessor", token.Accessor, "error", err)
		return false
	}
}

// login logs w in with its identity token, renewing the token while the login
// waits for a usable one. The login's events go to w's tasks.
func (h *consulLoginHook) login(alloc *structs.Allocation, w consulWorkload) (identitylogin.Result, error) {
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()

	name := w.identity.Name
	tokens := identitytoken.NewTokens()
	tokens.Accept(w.identity, alloc.NamedIdentityToken(structs.WorkloadIdentityRef{Owner: w.owner, IdentityName: name}))
	if tokens.Renewing() && h.renew != nil {
		renewer := &identitytoken.Renewer{
			Tokens: tokens,
			Renew:  identitytoken.OwnerRenewal(w.owner, h.alloc, h.renew),
			Deliver: func(_ context.Context, renewed map[string]string) error {
				tokens.Accept(w.identity, renewed[name])
				return nil
			},
			Logger: h.logger,
		}
		go renewer.Run(ctx)
	}
	emit := func(event *structs.TaskEvent) {
		for _, task := range w.tasks {
			h.emit(task, event.Copy())
		}
	}
	backend := h.logins.Backend(w.authMethod, h.nodeID, w.requestedBy)
	return identitylogin.Login(ctx, backend, name, func() string { return tokens.Get(name) }, emit, h.backoff, h.logger)
}

// consulLogoutHook logs the allocation's Consul tokens out once it has
// stopped. It runs after the group services hook, so services are deregistered
// before their tokens go.
type consulLogoutHook struct {
	login *consulLoginHook
}

func (consulLogoutHook) Name() string {
	return "consul_logout"
}

// Postrun logs out every saved token, including those of an allocation that
// had stopped before a client restart, and then clears the saved list. A
// failed logout is logged with the token's accessor so an operator can delete
// the token.
func (l consulLogoutHook) Postrun() error {
	h := l.login
	if h.logins == nil {
		return nil
	}
	allocID := h.alloc().ID
	saved, err := h.stateDB.GetAllocConsulTokens(allocID)
	if err != nil {
		return fmt.Errorf("failed to read saved Consul tokens: %w", err)
	}
	if saved == nil || len(saved.Tokens) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), consulLogoutTimeout)
	defer cancel()
	for _, token := range saved.Tokens {
		if err := h.logins.Logout(ctx, token.Secret); err != nil {
			h.logger.Error("failed to log out of Consul, delete the token by its accessor", "owner", token.Owner.String(), "accessor", token.Accessor, "error", err)
		}
	}
	return h.stateDB.PutAllocConsulTokens(allocID, nil)
}

// savedToken returns owner's token in tokens, or nil.
func savedToken(tokens *arstate.ConsulTokens, owner structs.WorkloadIdentityOwner) *arstate.ConsulToken {
	for _, token := range tokens.Tokens {
		if token.Owner == owner {
			return token
		}
	}
	return nil
}

// withToken returns a copy of tokens with token in place of its owner's
// previous one. It never changes tokens, which the state store may hold.
func withToken(tokens *arstate.ConsulTokens, token *arstate.ConsulToken) *arstate.ConsulTokens {
	next := &arstate.ConsulTokens{}
	for _, t := range tokens.Tokens {
		if t.Owner != token.Owner {
			next.Tokens = append(next.Tokens, t)
		}
	}
	next.Tokens = append(next.Tokens, token)
	return next
}
