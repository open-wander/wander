// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Vault Lease Tests
//
// Project: Wander
//
// Covers the lease a dynamic secret's read comes with, renewing it past its
// TTL, the report when it reaches its maximum TTL, revoking it, a token whose
// policy does not allow revoking, and stopping renewal without revoking.
// -------------------------------------------------------------------------------

package secrets

import (
	"context"
	"testing"
	"time"

	vapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// newLeases returns Leases on the test Vault with token, and a channel that
// receives each lease reported as ended.
func newLeases(t *testing.T, conf *config.Config, token string) (*Leases, chan Lease) {
	ended := make(chan Lease, 10)
	l, err := NewLeases(conf, "", token, testlog.HCLogger(t), func(l Lease, _ error) { ended <- l })
	must.NoError(t, err)
	t.Cleanup(l.Stop)
	return l, ended
}

// readLease reads new credentials as root and returns their lease and the
// accessor the fake Nomad gave them.
func readLease(t *testing.T, tv *testutil.TestVault, dyn *testutil.DynamicSecrets) (Lease, string) {
	s, err := tv.Client.Logical().Read(dyn.CredsPath)
	must.NoError(t, err)
	lease := Lease{
		ID:        s.LeaseID,
		Duration:  time.Duration(s.LeaseDuration) * time.Second,
		Renewable: s.Renewable,
		Secrets:   []string{"s"},
	}
	return lease, s.Data["accessor_id"].(string)
}

// alive reports whether Vault still holds the lease.
func alive(tv *testutil.TestVault, id string) bool {
	_, err := tv.Client.Sys().Lookup(id)
	return err == nil
}

// A dynamic secret's read comes with a lease, which the secrets that share the
// read share. A KV read has none.
func TestFetch_Leases(t *testing.T) {
	ci.Parallel(t)
	conf, _, tv := testSetup(t)
	dyn := tv.MountDynamicSecrets(t, "dyn", time.Minute, time.Hour)
	_, err := tv.Client.Logical().Write("kv1/app", map[string]any{"user": "u"})
	must.NoError(t, err)

	values, leases, err := Fetch(context.Background(), testConfig(conf, tv, &events{}), []*structs.Secret{
		vaultSecret("a", dyn.CredsPath, ""),
		vaultSecret("b", dyn.CredsPath, ""),
		vaultSecret("k", "kv1/app", ""),
	})
	must.NoError(t, err)
	must.Len(t, 1, leases)
	must.StrHasPrefix(t, dyn.CredsPath+"/", leases[0].ID)
	must.True(t, leases[0].Renewable)
	must.Eq(t, time.Minute, leases[0].Duration)
	must.SliceContainsAll(t, []string{"a", "b"}, leases[0].Secrets)
	must.Eq(t, []string{values["a"]["accessor_id"]}, dyn.Created())
	must.Eq(t, "u", values["k"]["user"])
}

// A renewed lease outlives its TTL, whether it comes from a fetch or was
// restored with only its ID. Vault's default policy is enough to renew.
func TestLeases_RenewPastTTL(t *testing.T) {
	ci.Parallel(t)
	conf, _, tv := testSetup(t)
	dyn := tv.MountDynamicSecrets(t, "dyn", 2*time.Second, time.Hour)
	token, err := tv.Client.Auth().Token().Create(&vapi.TokenCreateRequest{Policies: []string{"default"}})
	must.NoError(t, err)

	cases := []struct {
		name    string
		restore bool
	}{
		{name: "fetched"},
		{name: "restored", restore: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, ended := newLeases(t, conf, token.Auth.ClientToken)
			lease, accessor := readLease(t, tv, dyn)
			if tc.restore {
				lease = Lease{ID: lease.ID}
			}
			l.Renew(lease)

			time.Sleep(5 * time.Second)
			must.True(t, alive(tv, lease.ID))
			must.SliceNotContains(t, dyn.Revoked(), accessor)
			must.Eq(t, 0, len(ended))
		})
	}
}

// A lease that reaches its maximum TTL is reported once, with the secrets it
// backs.
func TestLeases_EndsAtMaxTTL(t *testing.T) {
	ci.Parallel(t)
	conf, _, tv := testSetup(t)
	dyn := tv.MountDynamicSecrets(t, "dyn", 2*time.Second, 4*time.Second)
	l, ended := newLeases(t, conf, tv.RootToken)
	lease, _ := readLease(t, tv, dyn)
	l.Renew(lease)

	select {
	case got := <-ended:
		must.Eq(t, lease.ID, got.ID)
		must.Eq(t, []string{"s"}, got.Secrets)
	case <-time.After(15 * time.Second):
		t.Fatal("the lease's end was not reported")
	}
	select {
	case got := <-ended:
		t.Fatalf("lease %s reported again", got.ID)
	case <-time.After(time.Second):
	}
}

// Revoke ends the lease, so Vault revokes the credentials, and the end is not
// reported. A token whose policy does not allow sys/leases/revoke leaves the
// lease to run out at its TTL. Stop ends the renewal only.
func TestLeases_RevokeAndStop(t *testing.T) {
	ci.Parallel(t)
	conf, _, tv := testSetup(t)
	dyn := tv.MountDynamicSecrets(t, "dyn", time.Minute, time.Hour)
	defaultToken, err := tv.Client.Auth().Token().Create(&vapi.TokenCreateRequest{Policies: []string{"default"}})
	must.NoError(t, err)

	cases := []struct {
		name    string
		token   string
		stop    bool
		revoked bool
	}{
		{name: "revoke", token: tv.RootToken, revoked: true},
		{name: "revoke refused", token: defaultToken.Auth.ClientToken},
		{name: "stop", token: tv.RootToken, stop: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, ended := newLeases(t, conf, tc.token)
			lease, accessor := readLease(t, tv, dyn)
			l.Renew(lease)
			if tc.stop {
				l.Stop()
			} else {
				l.Revoke(context.Background(), []string{lease.ID})
			}
			must.Eq(t, !tc.revoked, alive(tv, lease.ID))
			if tc.revoked {
				must.SliceContains(t, dyn.Revoked(), accessor)
			} else {
				must.SliceNotContains(t, dyn.Revoked(), accessor)
			}
			time.Sleep(500 * time.Millisecond)
			must.Eq(t, 0, len(ended))
		})
	}
}
