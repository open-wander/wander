// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Config Tests
//
// Project: Wander
//
// Covers copying, merging, comparing and converting the agent config block
// that describes an identity the servers add to tasks.
// -------------------------------------------------------------------------------

package config

import (
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/pointer"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// COPY AND EQUAL
// -------------------------------------------------------------------------

// TestWorkloadIdentityConfig_Copy copies a block and changes every field of the
// copy. The original keeps its values, so the copy shares no slice or pointer.
func TestWorkloadIdentityConfig_Copy(t *testing.T) {
	ci.Parallel(t)

	must.Nil(t, (*WorkloadIdentityConfig)(nil).Copy())

	orig := &WorkloadIdentityConfig{
		Audience: []string{"vault.io"},
		Env:      pointer.Of(true),
		File:     pointer.Of(false),
		TTL:      time.Hour,
		TTLHCL:   "1h",
	}
	c := orig.Copy()
	c.Audience[0] = "other"
	*c.Env = false
	*c.File = true
	c.TTL = time.Minute

	must.Eq(t, []string{"vault.io"}, orig.Audience)
	must.True(t, *orig.Env)
	must.False(t, *orig.File)
	must.Eq(t, time.Hour, orig.TTL)
}

// TestWorkloadIdentityConfig_Equal changes one field at a time. Each change
// makes the blocks unequal, and two nil blocks are equal.
func TestWorkloadIdentityConfig_Equal(t *testing.T) {
	ci.Parallel(t)

	must.Equal[*WorkloadIdentityConfig](t, nil, nil)
	must.NotEqual[*WorkloadIdentityConfig](t, nil, new(WorkloadIdentityConfig))

	must.StructEqual(t, &WorkloadIdentityConfig{
		Audience: []string{"vault.io"},
		Env:      pointer.Of(true),
		File:     pointer.Of(true),
		TTL:      time.Hour,
		TTLHCL:   "1h",
	}, []must.Tweak[*WorkloadIdentityConfig]{{
		Field: "Audience",
		Apply: func(c *WorkloadIdentityConfig) { c.Audience = []string{"other"} },
	}, {
		Field: "Env",
		Apply: func(c *WorkloadIdentityConfig) { c.Env = pointer.Of(false) },
	}, {
		Field: "File",
		Apply: func(c *WorkloadIdentityConfig) { c.File = nil },
	}, {
		Field: "TTL",
		Apply: func(c *WorkloadIdentityConfig) { c.TTL = time.Minute },
	}, {
		Field: "TTLHCL",
		Apply: func(c *WorkloadIdentityConfig) { c.TTLHCL = "1m" },
	}})
}

// -------------------------------------------------------------------------
// MERGE
// -------------------------------------------------------------------------

// TestWorkloadIdentityConfig_Merge merges blocks the way later config files
// override earlier ones. Set fields win, unset fields keep the earlier value.
func TestWorkloadIdentityConfig_Merge(t *testing.T) {
	ci.Parallel(t)

	base := &WorkloadIdentityConfig{
		Audience: []string{"vault.io"},
		Env:      pointer.Of(true),
		File:     pointer.Of(true),
		TTL:      time.Hour,
		TTLHCL:   "1h",
	}

	cases := []struct {
		name string
		a    *WorkloadIdentityConfig
		b    *WorkloadIdentityConfig
		exp  *WorkloadIdentityConfig
	}{
		{name: "both nil"},
		{name: "only a", a: base, exp: base},
		{name: "only b", b: base, exp: base},
		{
			name: "b overrides set fields",
			a:    base,
			b: &WorkloadIdentityConfig{
				Audience: []string{"openbao.org"},
				Env:      pointer.Of(false),
				TTL:      2 * time.Hour,
				TTLHCL:   "2h",
			},
			exp: &WorkloadIdentityConfig{
				Audience: []string{"openbao.org"},
				Env:      pointer.Of(false),
				File:     pointer.Of(true),
				TTL:      2 * time.Hour,
				TTLHCL:   "2h",
			},
		},
		{
			name: "empty b keeps a",
			a:    base,
			b:    &WorkloadIdentityConfig{},
			exp:  base,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.exp, tc.a.Merge(tc.b))
		})
	}
}

// -------------------------------------------------------------------------
// CONVERSION
// -------------------------------------------------------------------------

// TestWorkloadIdentityConfig_WorkloadIdentity converts a block into the named
// identity the servers add to a task. Unset env and file become false.
func TestWorkloadIdentityConfig_WorkloadIdentity(t *testing.T) {
	ci.Parallel(t)

	must.Nil(t, (*WorkloadIdentityConfig)(nil).WorkloadIdentity("vault_default"))

	c := &WorkloadIdentityConfig{
		Audience: []string{"vault.io"},
		File:     pointer.Of(true),
		TTL:      time.Hour,
	}
	wi := c.WorkloadIdentity("vault_default")
	must.Eq(t, &structs.WorkloadIdentity{
		Name:     "vault_default",
		Audience: []string{"vault.io"},
		File:     true,
		TTL:      time.Hour,
	}, wi)

	wi.Audience[0] = "other"
	must.Eq(t, []string{"vault.io"}, c.Audience)
}
