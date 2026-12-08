// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/consul/api"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/serviceregistration"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
)

// tokenAgent is a MockAgent that records the token of each service
// registration and TTL update by ID, and refuses registrations made with the
// token refuse.
type tokenAgent struct {
	*MockAgent
	mu     sync.Mutex
	refuse string
	tokens map[string]string
}

func (a *tokenAgent) ServiceRegisterOpts(service *api.AgentServiceRegistration, opts api.ServiceRegisterOpts) error {
	a.mu.Lock()
	refused := a.refuse != "" && opts.Token == a.refuse
	a.tokens[service.ID] = opts.Token
	a.mu.Unlock()
	if refused {
		return api.StatusError{Code: http.StatusForbidden, Body: "Permission denied"}
	}
	return a.MockAgent.ServiceRegisterOpts(service, opts)
}

func (a *tokenAgent) UpdateTTLOpts(id, _, _ string, q *api.QueryOptions) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokens["ttl:"+id] = q.Token
	return nil
}

func (a *tokenAgent) setRefuse(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refuse = token
}

func (a *tokenAgent) token(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tokens[id]
}

// testTokenClient returns a service client out of probation backed by a
// tokenAgent.
func testTokenClient(t *testing.T) (*ServiceClient, *tokenAgent) {
	agent := &tokenAgent{MockAgent: NewMockAgent(ossFeatures), tokens: make(map[string]string)}
	client := NewServiceClient(agent, NewNamespacesClient(NewMockNamespaces(nil), agent), testlog.HCLogger(t), true)
	client.deregisterProbationExpiry = time.Now().Add(-time.Minute)
	return client, agent
}

// syncNext merges the next pending operations and syncs them.
func syncNext(t *testing.T, client *ServiceClient) {
	t.Helper()
	client.merge(<-client.opCh)
	must.NoError(t, client.sync(syncNewOps))
}

// TestServiceClient_Tokens registers a workload whose service has a token of
// its own and one whose service has none. Each registers with its token, the
// second with the client's, and a TTL update uses its service's token.
func TestServiceClient_Tokens(t *testing.T) {
	ci.Parallel(t)

	client, agent := testTokenClient(t)
	own := testWorkload()
	own.Services[0].Checks = []*structs.ServiceCheck{{
		Name: "script", Type: structs.ServiceCheckScript, Command: "true", Interval: time.Minute, Timeout: time.Second,
	}}
	own.Token = func(*structs.Service) string { return "service-token" }
	other := testWorkload()

	must.NoError(t, client.RegisterWorkload(own))
	syncNext(t, client)
	must.NoError(t, client.RegisterWorkload(other))
	syncNext(t, client)

	ownID := serviceregistration.MakeAllocServiceID(own.AllocInfo.AllocID, own.Name(), own.Services[0])
	otherID := serviceregistration.MakeAllocServiceID(other.AllocInfo.AllocID, other.Name(), other.Services[0])
	must.Eq(t, "service-token", agent.token(ownID))
	must.Eq(t, "", agent.token(otherID))

	checkID := MakeCheckID(ownID, own.Services[0].Checks[0])
	must.NoError(t, client.UpdateTTL(checkID, "", "ok", api.HealthPassing))
	must.Eq(t, "service-token", agent.token("ttl:"+checkID))
}

// TestServiceClient_Refused has Consul refuse one workload's service token.
// The other workload still registers, the refused one's tasks hear of it once
// however many syncs it fails, and it registers once Consul accepts it.
func TestServiceClient_Refused(t *testing.T) {
	ci.Parallel(t)

	client, agent := testTokenClient(t)
	agent.setRefuse("bad-token")
	var events []string
	refused := testWorkload()
	refused.Services[0].Name = "refused"
	refused.Token = func(*structs.Service) string { return "bad-token" }
	refused.Events = func(e *structs.TaskEvent) { events = append(events, e.DisplayMessage) }
	other := testWorkload()

	must.NoError(t, client.RegisterWorkload(refused))
	syncNext(t, client)
	must.NoError(t, client.RegisterWorkload(other))
	syncNext(t, client)

	refusedID := serviceregistration.MakeAllocServiceID(refused.AllocInfo.AllocID, refused.Name(), refused.Services[0])
	otherID := serviceregistration.MakeAllocServiceID(other.AllocInfo.AllocID, other.Name(), other.Services[0])
	services, err := agent.ServicesWithFilterOpts("", nil)
	must.NoError(t, err)
	must.MapContainsKey(t, services, otherID)
	must.MapNotContainsKey(t, services, refusedID)
	must.Eq(t, []string{`Consul refused to register service "refused": Unexpected response code: 403 (Permission denied)`}, events)

	agent.setRefuse("")
	must.NoError(t, client.sync(syncPeriodic))
	services, err = agent.ServicesWithFilterOpts("", nil)
	must.NoError(t, err)
	must.MapContainsKey(t, services, refusedID)
	must.Len(t, 1, events)
}
