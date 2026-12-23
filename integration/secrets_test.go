// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secret Block Integration Tests
//
// Project: Wander
//
// A task reads a Nomad Variable, a Vault secret and a secret from the
// wander-it plugin the node image installs, and uses them in its env, its
// driver config and an artifact header. A plugin installed or removed while
// a client runs is listed or dropped on reload, and a running task survives a
// client restart while its plugin is missing. A task's dynamic Vault secret,
// Wander ACL credentials from Vault's nomad secrets engine pointed at the
// cluster's own servers, keeps its lease while the task runs, and the lease
// and the credentials are revoked once the job stops. Vault is set up with the
// dev root token.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	vaultapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/api"
	"github.com/shoenig/test/must"
)

// secretsPluginDir is the secrets directory under the clients'
// common_plugin_dir, where the node image installs the wander-it plugin.
const secretsPluginDir = "/usr/local/lib/wander/plugins/secrets"

// secretsRetryTimeout bounds how long a restored task's secrets hook takes
// to try a failed plugin again: the first three waits of its backoff, and
// time to notice the plugin is back.
const secretsRetryTimeout = 3 * time.Minute

// secretsVarPath is the Nomad Variable the secrets job reads, at the job's own
// path, which the task's workload identity may read.
const secretsVarPath = "nomad/jobs/secrets"

// leaseTTL is the TTL of the dynamic secret's lease, short so that the test can
// wait past it.
const leaseTTL = 20 * time.Second

// dynamicMount is where Vault's nomad secrets engine is mounted.
const dynamicMount = "wander-it-dyn"

// TestSecrets_Providers proves a task gets a secret from each provider in its
// env and its driver config, and a plugin secret in an artifact header. The
// plugin's env holds a Vault token from the variable, so the plugin also
// shows that a plugin secret's env can use a secret fetched before it.
func TestSecrets_Providers(t *testing.T) {
	alloc, _ := runSecretsJob(t)

	want := "user=wander-it-user password=correct-horse-battery-staple plugin=token:secrets"
	for _, file := range []string{"sleep/local/env.txt", "sleep/local/config.txt"} {
		eventually(t, jobTimeout, fileIs(alloc.ID, file, want))
	}

	db, err := allocFile(servers["wander-server-1"], alloc.ID, "sleep/local/db.json")
	must.NoError(t, err)
	must.StrContains(t, db, "correct-horse-battery-staple")
}

// TestSecrets_PluginReload proves a plugin installed while a client runs is
// listed once the client reloads, and its attribute is removed when the
// plugin is gone and the client reloads again.
func TestSecrets_PluginReload(t *testing.T) {
	node := clientNodes(t)[0]
	const attr = "plugins.secrets.wander-it-extra.version"
	extra := secretsPluginDir + "/wander-it-extra"

	advertised := func(want string) func() error {
		return func() error {
			n, _, err := admin().Nodes().Info(node.ID, nil)
			if err != nil {
				return err
			}
			if got := n.Attributes[attr]; got != want {
				return fmt.Errorf("%s is %q, want %q", attr, got, want)
			}
			return nil
		}
	}

	t.Cleanup(func() {
		_, _, _ = execIn(node.Service, "rm", "-f", extra)
		_, _, _ = execIn(node.Service, "agentctl", "reload")
	})
	mustExec(t, node.Service, "cp", secretsPluginDir+"/wander-it", extra)
	agentctl(t, node.Service, "reload")
	eventually(t, jobTimeout, advertised("1.0.0"))

	mustExec(t, node.Service, "rm", extra)
	agentctl(t, node.Service, "reload")
	eventually(t, jobTimeout, advertised(""))
}

// TestSecrets_ClientRestartKeepsTask proves a running task keeps running when
// its plugin is missing after a client restart. The client names the failure
// in a task event and fetches the secrets again once the plugin is back: a
// task restart then gets a value changed while the client was retrying.
func TestSecrets_ClientRestartKeepsTask(t *testing.T) {
	alloc, vaultToken := runSecretsJob(t)
	svc := serviceOfNode(t, alloc.NodeID)
	plugin := secretsPluginDir + "/wander-it"

	t.Cleanup(func() {
		_, _, _ = execIn(svc, "sh", "-c", "[ -e "+plugin+" ] || mv "+plugin+".off "+plugin)
		restoreAgent(t, svc)
	})
	mustExec(t, svc, "mv", plugin, plugin+".off")
	agentctl(t, svc, "restart")
	waitAgentUp(t, svc)

	events := func() ([]*api.TaskEvent, error) {
		a, _, err := admin().Allocations().Info(alloc.ID, nil)
		if err != nil {
			return nil, err
		}
		if a.ClientStatus != api.AllocClientStatusRunning {
			return nil, fmt.Errorf("alloc is %s", a.ClientStatus)
		}
		return a.TaskStates["sleep"].Events, nil
	}
	eventually(t, secretsRetryTimeout, func() error {
		evs, err := events()
		if err != nil {
			return err
		}
		for _, ev := range evs {
			if ev.Type == "Task hook message" && strings.Contains(ev.Message, `plugin not found: "wander-it"`) {
				return nil
			}
		}
		return fmt.Errorf("no plugin not found event yet")
	})

	putSecretsVar(t, "wander-it-user-2", vaultToken)
	mustExec(t, svc, "mv", plugin+".off", plugin)
	a, _, err := admin().Allocations().Info(alloc.ID, nil)
	must.NoError(t, err)
	must.NoError(t, admin().Allocations().Restart(a, "sleep", nil))
	want := "user=wander-it-user-2 password=correct-horse-battery-staple plugin=token:secrets"
	eventually(t, secretsRetryTimeout, fileIs(alloc.ID, "sleep/local/env.txt", want))

	evs, err := events()
	must.NoError(t, err)
	for _, ev := range evs {
		must.NotEq(t, "Not Restarting", ev.Type)
		must.NotEq(t, "Task hook failed", ev.Type)
	}
	must.Eq(t, alloc.ID, runningAllocs(t, admin(), alloc.JobID, 1)[0].ID)
}

// TestSecrets_DynamicLease proves the client renews a dynamic secret's lease
// past its TTL while the task runs, so the credentials it gave stay valid, and
// revokes the lease when the job stops, which deletes the credentials.
func TestSecrets_DynamicLease(t *testing.T) {
	client := servers["wander-server-1"]
	mountDynamicSecrets(t, client)
	jobID := runJob(t, client, "secret-lease")
	allocID := runningAllocs(t, client, jobID, 1)[0].ID

	var accessor string
	eventually(t, vaultTimeout, func() error {
		out, err := allocFile(client, allocID, "sleep/local/accessor")
		if err != nil {
			return err
		}
		accessor = strings.TrimSpace(out)
		if accessor == "" {
			return errors.New("accessor not written yet")
		}
		return nil
	})
	leases := dynamicLeases(t)
	must.Len(t, 1, leases)

	time.Sleep(2 * leaseTTL)
	must.Eq(t, leases, dynamicLeases(t))
	_, _, err := client.ACLTokens().Info(accessor, nil)
	must.NoError(t, err, must.Sprint("the credentials outlive the lease TTL"))

	_, _, err = client.Jobs().Deregister(jobID, false, nil)
	must.NoError(t, err)
	eventually(t, vaultTimeout, func() error {
		if l := dynamicLeases(t); len(l) != 0 {
			return fmt.Errorf("leases %v are not revoked", l)
		}
		if _, _, err := client.ACLTokens().Info(accessor, nil); httpStatus(err) != http.StatusNotFound {
			return fmt.Errorf("token %s is not deleted: %v", accessor, err)
		}
		return nil
	})
}

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// putSecretsVar writes the variable the secrets job reads, with a Vault token
// that can read the job's Vault secret.
func putSecretsVar(t *testing.T, user, vaultToken string) {
	t.Helper()
	_, _, err := servers["wander-server-1"].Variables().Create(&api.Variable{
		Path:  secretsVarPath,
		Items: api.VariableItems{"user": user, "vault_token": vaultToken},
	}, nil)
	must.NoError(t, err)
}

// runSecretsJob stores the variable the secrets job reads, runs the job and
// returns its running alloc and the Vault token in the variable.
func runSecretsJob(t *testing.T) (*api.AllocationListStub, string) {
	t.Helper()
	client := servers["wander-server-1"]
	token, err := vaultClient.Auth().Token().Create(&vaultapi.TokenCreateRequest{
		Policies: []string{"wander-it-read"},
		TTL:      "15m",
	})
	must.NoError(t, err)

	putSecretsVar(t, "wander-it-user", token.Auth.ClientToken)
	t.Cleanup(func() {
		if _, err := client.Variables().Delete(secretsVarPath, nil); err != nil {
			t.Logf("delete %s: %v", secretsVarPath, err)
		}
	})

	jobID := runJob(t, client, "secrets")
	return runningAllocs(t, client, jobID, 1)[0], token.Auth.ClientToken
}

// fileIs returns a check that the alloc's file at path holds want.
func fileIs(allocID, path, want string) func() error {
	return func() error {
		out, err := allocFile(servers["wander-server-1"], allocID, path)
		if err != nil {
			return err
		}
		if out != want {
			return fmt.Errorf("%s is %q, want %q", path, out, want)
		}
		return nil
	}
}

// mountDynamicSecrets mounts Vault's nomad secrets engine with a management
// token of the cluster, and a role whose credentials have leases of leaseTTL,
// and writes the policy the test job's task token reads them with. The mount
// and the token are removed when the test ends.
func mountDynamicSecrets(t *testing.T, client *api.Client) {
	t.Helper()
	token, _, err := client.ACLTokens().Create(&api.ACLToken{Name: "vault-nomad-engine", Type: "management"}, nil)
	must.NoError(t, err)
	t.Cleanup(func() {
		if _, err := client.ACLTokens().Delete(token.AccessorID, nil); err != nil {
			t.Logf("delete token: %v", err)
		}
	})

	must.NoError(t, vaultClient.Sys().Mount(dynamicMount, &vaultapi.MountInput{Type: "nomad"}))
	t.Cleanup(func() {
		if err := vaultClient.Sys().Unmount(dynamicMount); err != nil {
			t.Logf("unmount %s: %v", dynamicMount, err)
		}
	})
	writes := []struct {
		path string
		data map[string]any
	}{
		{dynamicMount + "/config/access", map[string]any{"address": "http://10.77.0.31:4646", "token": token.SecretID}},
		{dynamicMount + "/config/lease", map[string]any{"ttl": int(leaseTTL.Seconds()), "max_ttl": 3600}},
		{dynamicMount + "/role/lease", map[string]any{"type": "management"}},
	}
	for _, w := range writes {
		_, err := vaultClient.Logical().Write(w.path, w.data)
		must.NoError(t, err, must.Sprintf("write %s", w.path))
	}

	must.NoError(t, vaultClient.Sys().PutPolicy("wander-it-lease", `
path "`+dynamicMount+`/creds/lease" {
  capabilities = ["read"]
}
path "sys/leases/revoke" {
  capabilities = ["update"]
}
`))
}

// dynamicLeases returns the IDs of the leases Vault holds for the test role's
// credentials.
func dynamicLeases(t *testing.T) []string {
	t.Helper()
	s, err := vaultClient.Logical().List("sys/leases/lookup/" + dynamicMount + "/creds/lease/")
	must.NoError(t, err)
	if s == nil {
		return nil
	}
	keys, _ := s.Data["keys"].([]any)
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, fmt.Sprint(k))
	}
	return ids
}
