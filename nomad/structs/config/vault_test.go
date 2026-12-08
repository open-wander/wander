// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"reflect"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestVaultConfig_Merge(t *testing.T) {
	ci.Parallel(t)

	c1 := &VaultConfig{
		Enabled:              new(false),
		Token:                "1",
		Role:                 "1",
		AllowUnauthenticated: new(true),
		TaskTokenTTL:         "1",
		Addr:                 "1",
		TLSCaFile:            "1",
		TLSCaPath:            "1",
		TLSCertFile:          "1",
		TLSKeyFile:           "1",
		TLSSkipVerify:        new(true),
		TLSServerName:        "1",
	}

	c2 := &VaultConfig{
		Enabled:              new(true),
		Token:                "2",
		Role:                 "2",
		AllowUnauthenticated: new(false),
		TaskTokenTTL:         "2",
		Addr:                 "2",
		TLSCaFile:            "2",
		TLSCaPath:            "2",
		TLSCertFile:          "2",
		TLSKeyFile:           "2",
		TLSSkipVerify:        nil,
		TLSServerName:        "2",
	}

	e := &VaultConfig{
		Enabled:              new(true),
		Token:                "2",
		Role:                 "2",
		AllowUnauthenticated: new(false),
		TaskTokenTTL:         "2",
		Addr:                 "2",
		TLSCaFile:            "2",
		TLSCaPath:            "2",
		TLSCertFile:          "2",
		TLSKeyFile:           "2",
		TLSSkipVerify:        new(true),
		TLSServerName:        "2",
	}

	result := c1.Merge(c2)
	if !reflect.DeepEqual(result, e) {
		t.Fatalf("bad:\n%#v\n%#v", result, e)
	}
}

func TestVaultConfig_Equals(t *testing.T) {
	ci.Parallel(t)

	c1 := &VaultConfig{
		Enabled:              new(false),
		Token:                "1",
		Role:                 "1",
		Namespace:            "1",
		AllowUnauthenticated: new(true),
		TaskTokenTTL:         "1",
		Addr:                 "1",
		ConnectionRetryIntv:  time.Second,
		TLSCaFile:            "1",
		TLSCaPath:            "1",
		TLSCertFile:          "1",
		TLSKeyFile:           "1",
		TLSSkipVerify:        new(true),
		TLSServerName:        "1",
	}

	c2 := &VaultConfig{
		Enabled:              new(false),
		Token:                "1",
		Role:                 "1",
		Namespace:            "1",
		AllowUnauthenticated: new(true),
		TaskTokenTTL:         "1",
		Addr:                 "1",
		ConnectionRetryIntv:  time.Second,
		TLSCaFile:            "1",
		TLSCaPath:            "1",
		TLSCertFile:          "1",
		TLSKeyFile:           "1",
		TLSSkipVerify:        new(true),
		TLSServerName:        "1",
	}

	must.Equal(t, c1, c2)

	c3 := &VaultConfig{
		Enabled:              new(true),
		Token:                "1",
		Role:                 "1",
		Namespace:            "1",
		AllowUnauthenticated: new(true),
		TaskTokenTTL:         "1",
		Addr:                 "1",
		ConnectionRetryIntv:  time.Second,
		TLSCaFile:            "1",
		TLSCaPath:            "1",
		TLSCertFile:          "1",
		TLSKeyFile:           "1",
		TLSSkipVerify:        new(true),
		TLSServerName:        "1",
	}

	c4 := &VaultConfig{
		Enabled:              new(false),
		Token:                "1",
		Role:                 "1",
		Namespace:            "1",
		AllowUnauthenticated: new(true),
		TaskTokenTTL:         "1",
		Addr:                 "1",
		ConnectionRetryIntv:  time.Second,
		TLSCaFile:            "1",
		TLSCaPath:            "1",
		TLSCertFile:          "1",
		TLSKeyFile:           "1",
		TLSSkipVerify:        new(true),
		TLSServerName:        "1",
	}

	must.NotEqual(t, c3, c4)
}

// TestVaultConfig_IdentityFields covers the workload identity settings. The
// JWT auth path defaults to jwt-nomad, a later file overrides it and merges the
// default identity field by field, and copies share no identity block.
func TestVaultConfig_IdentityFields(t *testing.T) {
	ci.Parallel(t)

	must.Eq(t, DefaultVaultJWTAuthBackendPath, DefaultVaultConfig().JWTAuthBackendPath)

	a := &VaultConfig{
		JWTAuthBackendPath: "jwt-nomad",
		DefaultIdentity: &WorkloadIdentityConfig{
			Audience: []string{"vault.io"},
			TTL:      time.Hour,
		},
	}
	b := &VaultConfig{
		JWTAuthBackendPath: "jwt-bao",
		DefaultIdentity:    &WorkloadIdentityConfig{File: new(true)},
	}
	merged := a.Merge(b)
	must.Eq(t, "jwt-bao", merged.JWTAuthBackendPath)
	must.Eq(t, &WorkloadIdentityConfig{
		Audience: []string{"vault.io"},
		File:     new(true),
		TTL:      time.Hour,
	}, merged.DefaultIdentity)

	c := a.Copy()
	c.DefaultIdentity.Audience[0] = "other"
	must.Eq(t, []string{"vault.io"}, a.DefaultIdentity.Audience)

	must.True(t, a.Equal(a.Copy()))
	c = a.Copy()
	c.JWTAuthBackendPath = "jwt-bao"
	must.False(t, a.Equal(c))
	c = a.Copy()
	c.DefaultIdentity.TTL = time.Minute
	must.False(t, a.Equal(c))
	c = a.Copy()
	c.DefaultIdentity = nil
	must.False(t, a.Equal(c))
}
