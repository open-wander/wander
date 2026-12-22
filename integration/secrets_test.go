// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secret Block Integration Tests
//
// Project: Wander
//
// A task's dynamic Vault secret, Wander ACL credentials from Vault's nomad
// secrets engine pointed at the cluster's own servers, keeps its lease while
// the task runs, and the lease and the credentials are revoked once the job
// stops. Vault is set up with the dev root token.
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

// leaseTTL is the TTL of the dynamic secret's lease, short so that the test can
// wait past it.
const leaseTTL = 20 * time.Second

// dynamicMount is where Vault's nomad secrets engine is mounted.
const dynamicMount = "wander-it-dyn"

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
