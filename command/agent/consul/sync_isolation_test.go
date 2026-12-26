// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"errors"
	"slices"
	"testing"

	"github.com/hashicorp/consul/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

var errDeregister = errors.New("deregistration failed")

// failingAgent fails to deregister chosen IDs and records what it was asked to
// deregister.
type failingAgent struct {
	*MockAgent
	fail         map[string]bool
	deregistered []string
}

func (a *failingAgent) ServiceDeregisterOpts(id string, q *api.QueryOptions) error {
	a.deregistered = append(a.deregistered, id)
	if a.fail[id] {
		return errDeregister
	}
	return a.MockAgent.ServiceDeregisterOpts(id, q)
}

func (a *failingAgent) CheckDeregisterOpts(id string, q *api.QueryOptions) error {
	a.deregistered = append(a.deregistered, id)
	if a.fail[id] {
		return errDeregister
	}
	return a.MockAgent.CheckDeregisterOpts(id, q)
}

func setupFailing(t *testing.T) (*testFakeCtx, *failingAgent) {
	ctx := setupFake(t)
	agent := &failingAgent{MockAgent: ctx.FakeConsul, fail: map[string]bool{}}
	ctx.ServiceClient.agentAPI = agent
	return ctx, agent
}

func seedService(t *testing.T, agent *failingAgent, id string) {
	t.Helper()
	must.NoError(t, agent.ServiceRegisterOpts(&api.AgentServiceRegistration{ID: id, Name: "seeded"}, api.ServiceRegisterOpts{}))
}

// An entry Consul will not remove must not keep the other entries from being
// removed, or the workloads from being registered.
func TestSync_FailedDeregistrationIsIsolated(t *testing.T) {
	ci.Parallel(t)
	ctx, agent := setupFailing(t)

	const stuck = "_nomad-task-a-stuck"
	const stale = "_nomad-task-b-stale"
	const stuckCheck = "_nomad-check-stuck"
	const staleCheck = "_nomad-check-stale"
	seedService(t, agent, stuck)
	seedService(t, agent, stale)
	for _, id := range []string{stuckCheck, staleCheck} {
		must.NoError(t, agent.CheckRegisterOpts(&api.AgentCheckRegistration{ID: id, ServiceID: stuck}, nil))
	}
	agent.fail[stuck] = true
	agent.fail[stuckCheck] = true

	must.NoError(t, ctx.ServiceClient.RegisterWorkload(ctx.Workload))
	ctx.ServiceClient.merge(<-ctx.ServiceClient.opCh)

	// The failure is still reported, so that the sync is retried.
	must.ErrorIs(t, ctx.ServiceClient.sync(syncNewOps), errDeregister)

	services := agent.services["default"]
	must.MapContainsKey(t, services, stuck)
	must.MapNotContainsKey(t, services, stale)
	must.MapNotContainsKey(t, agent.checks["default"], staleCheck)
	must.MapLen(t, 2, services, must.Sprint("the workload was not registered"))
}

func TestSync_Deregistration(t *testing.T) {
	ci.Parallel(t)

	const parent = "_nomad-task-alloc-group-g-web-http"
	cases := []struct {
		name  string
		seed  []string
		known []string
		want  []string
	}{
		{
			name: "suffix without a parent is an ordinary service",
			seed: []string{"_nomad-task-alloc-group-g-pay-a-sidecar-proxy"},
			want: []string{"_nomad-task-alloc-group-g-pay-a-sidecar-proxy"},
		},
		{
			name:  "sidecar of a wanted service stays",
			seed:  []string{parent, parent + sidecarSuffix},
			known: []string{parent},
			want:  nil,
		},
		{
			name:  "sidecar of a wanted service that Consul lost stays",
			seed:  []string{parent + sidecarSuffix},
			known: []string{parent},
			want:  nil,
		},
		{
			name: "sidecar is removed before its parent",
			seed: []string{parent, parent + sidecarSuffix},
			want: []string{parent + sidecarSuffix, parent},
		},
		{
			name: "slash in a group name is removed as before",
			seed: []string{"_nomad-task-alloc-group-team/api-web-http"},
			want: []string{"_nomad-task-alloc-group-team/api-web-http"},
		},
		{
			name: "dot dot segment would name another service",
			seed: []string{"_nomad-task-alloc-group-x/../_nomad-task-other-web-http"},
			want: nil,
		},
		{
			name: "dot segment",
			seed: []string{"_nomad-task-alloc-group-x/./y-web-http"},
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, agent := setupFailing(t)
			for _, id := range tc.seed {
				seedService(t, agent, id)
			}
			for _, id := range tc.known {
				ctx.ServiceClient.services[id] = &api.AgentServiceRegistration{ID: id, Name: "seeded"}
			}

			must.NoError(t, ctx.ServiceClient.sync(syncPeriodic))

			got := slices.Clone(agent.deregistered)
			must.Eq(t, tc.want, got)
		})
	}
}

// Consul objects to removing a parent before its sidecar, so a sidecar that
// cannot be removed keeps its parent for the next attempt.
func TestSync_ParentKeptWhenSidecarCannotBeRemoved(t *testing.T) {
	ci.Parallel(t)
	ctx, agent := setupFailing(t)

	const parent = "_nomad-task-alloc-group-g-web-http"
	seedService(t, agent, parent)
	seedService(t, agent, parent+sidecarSuffix)
	agent.fail[parent+sidecarSuffix] = true

	must.ErrorIs(t, ctx.ServiceClient.sync(syncPeriodic), errDeregister)

	must.SliceNotContains(t, agent.deregistered, parent)
	must.MapContainsKey(t, agent.services["default"], parent)
}

var (
	errRegister = errors.New("registration failed")
	errQuery    = errors.New("query failed")
)

// laterFailure fails a step of the sync that follows the deregistrations.
type laterFailure struct {
	*failingAgent
	services, checksQuery, checks bool
}

func (a *laterFailure) ServiceRegisterOpts(s *api.AgentServiceRegistration, o api.ServiceRegisterOpts) error {
	if a.services {
		return errRegister
	}
	return a.failingAgent.ServiceRegisterOpts(s, o)
}

func (a *laterFailure) ChecksWithFilterOpts(f string, q *api.QueryOptions) (map[string]*api.AgentCheck, error) {
	if a.checksQuery {
		return nil, errQuery
	}
	return a.failingAgent.ChecksWithFilterOpts(f, q)
}

func (a *laterFailure) CheckRegisterOpts(c *api.AgentCheckRegistration, q *api.QueryOptions) error {
	if a.checks {
		return errRegister
	}
	return a.failingAgent.CheckRegisterOpts(c, q)
}

// A later failure must not hide that an entry could not be removed.
func TestSync_LaterFailureKeepsDeregistrationErrors(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name  string
		agent laterFailure
		want  error
	}{
		{name: "service registration", agent: laterFailure{services: true}, want: errRegister},
		{name: "check query", agent: laterFailure{checksQuery: true}, want: errQuery},
		{name: "check registration", agent: laterFailure{checks: true}, want: errRegister},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, agent := setupFailing(t)
			const stuck = "_nomad-task-a-stuck"
			seedService(t, agent, stuck)
			agent.fail[stuck] = true
			later := tc.agent
			later.failingAgent = agent
			ctx.ServiceClient.agentAPI = &later
			ctx.ServiceClient.services["_nomad-task-new"] = &api.AgentServiceRegistration{ID: "_nomad-task-new", Name: "new"}
			ctx.ServiceClient.checks["_nomad-check-new"] = &api.AgentCheckRegistration{ID: "_nomad-check-new", ServiceID: "_nomad-task-new"}

			err := ctx.ServiceClient.sync(syncPeriodic)

			must.ErrorIs(t, err, tc.want)
			must.ErrorIs(t, err, errDeregister)
		})
	}
}
