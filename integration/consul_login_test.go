// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Consul Login Integration Tests
//
// Project: Wander
//
// Tasks and services log in to Consul with their workload identities. Consul
// denies by default and the Wander clients hold the narrow wander-client
// token, so each test shows a token of the task's or service's own at work: a
// template renders a key only the task's role can read, a service holds a
// login token while it is registered, two Connect services talk through
// sidecars bootstrapped with their services' tokens, and a login no binding
// rule matches fails the task.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"fmt"
	"strings"
	"testing"

	consulapi "github.com/hashicorp/consul/api"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

const (
	// consulAuthMethod is the auth method Wander clients log in with by
	// default, for tasks and services alike.
	consulAuthMethod = "nomad-workloads"

	// consulTaskKey is a key the nomad-default-tasks role reads and the
	// Wander clients' token does not.
	consulTaskKey = "wander-it-task/message"

	// refusedNamespace is a Wander namespace the tasks binding rule does not
	// match.
	refusedNamespace = "it-consul-refused"
)

// setupConsulLogins creates the JWT auth method Wander's tokens log in with,
// against server 1's JWKS, and two binding rules: a service gets a service
// identity named by its nomad_service claim, and a task in the default
// namespace gets the nomad-default-tasks role, which reads consulTaskKey.
// This is the operations guide's setup, except that the tasks rule matches
// the default namespace only, so TestConsulLogin_Refused has a login to
// refuse. JWTSupportedAlgs stays unset: Consul refuses EdDSA in the list but
// does not enforce the list at login.
func setupConsulLogins(c *consulapi.Client) error {
	acl := c.ACL()
	policy, _, err := acl.PolicyCreate(&consulapi.ACLPolicy{
		Name:  "wander-it-tasks",
		Rules: `key_prefix "wander-it-task/" { policy = "read" }`,
	}, nil)
	if err != nil {
		return fmt.Errorf("consul tasks policy: %w", err)
	}
	_, _, err = acl.RoleCreate(&consulapi.ACLRole{
		Name:     "nomad-default-tasks",
		Policies: []*consulapi.ACLRolePolicyLink{{ID: policy.ID}},
	}, nil)
	if err != nil {
		return fmt.Errorf("consul tasks role: %w", err)
	}

	_, _, err = acl.AuthMethodCreate(&consulapi.ACLAuthMethod{
		Name: consulAuthMethod,
		Type: "jwt",
		Config: map[string]any{
			"JWKSURL":        "http://10.77.0.31:4646/.well-known/jwks.json",
			"BoundAudiences": []string{"consul.io"},
			"ClaimMappings": map[string]string{
				"nomad_namespace": "nomad_namespace",
				"nomad_job_id":    "nomad_job_id",
				"nomad_task":      "nomad_task",
				"nomad_service":   "nomad_service",
			},
		},
	}, nil)
	if err != nil {
		return fmt.Errorf("consul auth method: %w", err)
	}

	rules := []*consulapi.ACLBindingRule{
		{
			AuthMethod: consulAuthMethod,
			Selector:   `"nomad_service" in value`,
			BindType:   consulapi.BindingRuleBindTypeService,
			BindName:   "${value.nomad_service}",
		},
		{
			AuthMethod: consulAuthMethod,
			Selector:   `"nomad_service" not in value and value.nomad_namespace == "default"`,
			BindType:   consulapi.BindingRuleBindTypeRole,
			BindName:   "nomad-${value.nomad_namespace}-tasks",
		},
	}
	for _, rule := range rules {
		if _, _, err := acl.BindingRuleCreate(rule, nil); err != nil {
			return fmt.Errorf("consul binding rule %s: %w", rule.Selector, err)
		}
	}
	return nil
}

// TestConsulLogin_TaskTemplate proves a task covered by a consul block renders
// a key with its own Consul token. The Wander clients' token is refused the
// key, so the file cannot have been rendered with it.
func TestConsulLogin_TaskTemplate(t *testing.T) {
	client := servers["wander-server-1"]
	kv := consulClient.KV()

	_, err := kv.Put(&consulapi.KVPair{Key: consulTaskKey, Value: []byte("from-the-task")}, nil)
	must.NoError(t, err)
	t.Cleanup(func() {
		if _, err := kv.Delete(consulTaskKey, nil); err != nil {
			t.Logf("delete %s: %v", consulTaskKey, err)
		}
	})
	_, _, err = kv.Get(consulTaskKey, &consulapi.QueryOptions{Token: consulClientToken})
	must.ErrorContains(t, err, "403", must.Sprint("the clients' token reads the key"))

	jobID := runJob(t, client, "consul-task-template")
	allocID := runningAllocs(t, client, jobID, 1)[0].ID
	eventually(t, consulTimeout, func() error {
		out, err := allocFile(client, allocID, "sleep/local/out.txt")
		if err != nil {
			return err
		}
		if out != "message=from-the-task\n" {
			return fmt.Errorf("out.txt is %q", out)
		}
		return nil
	})
}

// TestConsulLogin_Service proves a service logs in to Consul with its own
// identity and holds that token while it is registered, and that stopping the
// job deregisters the service and logs its token out.
func TestConsulLogin_Service(t *testing.T) {
	client := servers["wander-server-1"]
	jobID := runJob(t, client, "consul-login-service")
	runningAllocs(t, client, jobID, 1)
	passingInstances(t, "it-login-svc", "wander-it", 1)
	eventually(t, consulTimeout, func() error {
		return serviceLogins("it-login-svc", 1)
	})

	_, _, err := client.Jobs().Deregister(jobID, false, nil)
	must.NoError(t, err)
	eventually(t, consulTimeout, func() error {
		left, _, err := consulClient.Catalog().Service("it-login-svc", "", nil)
		if err != nil {
			return err
		}
		if len(left) != 0 {
			return fmt.Errorf("%d it-login-svc instances still in the catalog", len(left))
		}
		return serviceLogins("it-login-svc", 0)
	})
}

// TestConsulLogin_Connect proves two Connect services whose sidecars bootstrap
// with the services' own tokens reach each other once an intention allows it.
func TestConsulLogin_Connect(t *testing.T) {
	client := servers["wander-server-1"]
	entries := consulClient.ConfigEntries()
	_, _, err := entries.Set(&consulapi.ServiceIntentionsConfigEntry{
		Kind: consulapi.ServiceIntentions,
		Name: "it-api",
		Sources: []*consulapi.SourceIntention{
			{Name: "it-web", Action: consulapi.IntentionActionAllow},
		},
	}, nil)
	must.NoError(t, err)
	t.Cleanup(func() {
		if _, err := entries.Delete(consulapi.ServiceIntentions, "it-api", nil); err != nil {
			t.Logf("delete it-api intentions: %v", err)
		}
	})

	jobID := runJob(t, client, "consul-connect")
	var webAlloc string
	for _, a := range runningAllocs(t, client, jobID, 2) {
		if a.TaskGroup == "web" {
			webAlloc = a.ID
		}
	}
	must.NotEq(t, "", webAlloc, must.Sprint("no running web alloc"))
	eventually(t, consulTimeout, func() error {
		out, err := allocFile(client, webAlloc, "fetch/local/out.txt")
		if err != nil {
			return err
		}
		if out != "it-api says hello\n" {
			return fmt.Errorf("out.txt is %q", out)
		}
		return nil
	})
}

// TestConsulLogin_Refused proves a task whose login Consul refuses fails
// before it starts, with an event that says so.
func TestConsulLogin_Refused(t *testing.T) {
	client := servers["wander-server-1"]
	_, err := client.Namespaces().Register(&api.Namespace{Name: refusedNamespace}, nil)
	must.NoError(t, err)
	t.Cleanup(func() {
		if _, err := client.Namespaces().Delete(refusedNamespace, nil); err != nil {
			t.Logf("delete namespace %s: %v", refusedNamespace, err)
		}
	})

	jobID := runJobAs(t, client, "consul-refused", "", refusedNamespace, nil)
	eventually(t, jobTimeout, func() error {
		allocs, _, err := client.Jobs().Allocations(jobID, false, &api.QueryOptions{Namespace: refusedNamespace})
		if err != nil {
			return err
		}
		for _, alloc := range allocs {
			state := alloc.TaskStates["sleep"]
			if state == nil || !state.Failed {
				continue
			}
			var messages []string
			for _, event := range state.Events {
				if strings.Contains(event.DisplayMessage, "Consul: login refused") {
					return nil
				}
				messages = append(messages, event.DisplayMessage)
			}
			return fmt.Errorf("task failed without a refused login event: %q", messages)
		}
		return fmt.Errorf("no alloc of %s has failed yet", jobID)
	})
}

// serviceLogins checks that Consul holds want tokens from Wander's auth method
// with a service identity for service.
func serviceLogins(service string, want int) error {
	tokens, _, err := consulClient.ACL().TokenList(nil)
	if err != nil {
		return err
	}
	got := 0
	for _, token := range tokens {
		if token.AuthMethod != consulAuthMethod {
			continue
		}
		for _, identity := range token.ServiceIdentities {
			if identity.ServiceName == service {
				got++
			}
		}
	}
	if got != want {
		return fmt.Errorf("%d Consul login tokens for %s, want %d", got, service, want)
	}
	return nil
}
