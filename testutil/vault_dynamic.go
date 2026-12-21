// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Dynamic Vault Secrets for Tests
//
// Project: Wander
//
// Gives a test Vault a secrets engine whose reads come with a lease, as
// database or cloud credentials do, without an outside service: Vault's nomad
// secrets engine pointed at a fake Nomad ACL API that records the tokens Vault
// creates and revokes.
// -------------------------------------------------------------------------------

package testutil

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"

	vapi "github.com/hashicorp/vault/api"
	testing "github.com/mitchellh/go-testing-interface"
	"github.com/open-wander/wander/helper/uuid"
)

// DynamicSecrets is a dynamic secrets engine mounted on a test Vault. Each read
// of CredsPath returns new credentials, an accessor_id and a secret_id, with a
// lease.
type DynamicSecrets struct {
	CredsPath string

	mu      sync.Mutex
	created []string
	revoked []string
}

// Created returns the accessor IDs of the credentials Vault has created.
func (d *DynamicSecrets) Created() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.created)
}

// Revoked returns the accessor IDs of the credentials Vault has revoked,
// which happens when their lease is revoked or runs out.
func (d *DynamicSecrets) Revoked() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.revoked)
}

// MountDynamicSecrets mounts Vault's nomad secrets engine at mount, with
// leases of ttl that can be renewed up to maxTTL, and returns it. The engine
// reaches a fake Nomad ACL API that lives until the test ends.
func (tv *TestVault) MountDynamicSecrets(t testing.T, mount string, ttl, maxTTL time.Duration) *DynamicSecrets {
	d := &DynamicSecrets{CredsPath: mount + "/creds/test"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/acl/token" && (r.Method == http.MethodPut || r.Method == http.MethodPost):
			accessor := uuid.Generate()
			d.mu.Lock()
			d.created = append(d.created, accessor)
			d.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AccessorID": accessor,
				"SecretID":   uuid.Generate(),
				"Type":       "management",
			})
		case strings.HasPrefix(r.URL.Path, "/v1/acl/token/") && r.Method == http.MethodDelete:
			d.mu.Lock()
			d.revoked = append(d.revoked, strings.TrimPrefix(r.URL.Path, "/v1/acl/token/"))
			d.mu.Unlock()
			_, _ = w.Write([]byte("true"))
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	t.Cleanup(srv.Close)

	sys := tv.Client.Sys()
	if err := sys.Mount(mount, &vapi.MountInput{Type: "nomad"}); err != nil {
		t.Fatalf("mount %s: %v", mount, err)
	}
	logical := tv.Client.Logical()
	for path, data := range map[string]map[string]any{
		mount + "/config/access": {"address": srv.URL, "token": uuid.Generate()},
		mount + "/config/lease":  {"ttl": int(ttl.Seconds()), "max_ttl": int(maxTTL.Seconds())},
		mount + "/role/test":     {"type": "management"},
	} {
		if _, err := logical.Write(path, data); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return d
}
