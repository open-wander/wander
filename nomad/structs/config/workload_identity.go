// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Config
//
// Project: Wander
//
// The agent config block that describes a workload identity the servers add
// to tasks or Consul services at registration, such as vault.default_identity
// or consul.service_identity. It carries the same fields as a job's identity
// block and converts into one.
// -------------------------------------------------------------------------------

package config

import (
	"slices"
	"time"

	"github.com/open-wander/wander/helper/pointer"
	"github.com/open-wander/wander/nomad/structs"
)

// -------------------------------------------------------------------------
// TYPES
// -------------------------------------------------------------------------

// WorkloadIdentityConfig is a workload identity block in the agent config. TTL
// is parsed from TTLHCL after decoding, and ExtraKeysHCL collects unknown keys
// so they can be reported as errors.
type WorkloadIdentityConfig struct {
	Audience     []string      `hcl:"aud"`
	Env          *bool         `hcl:"env"`
	File         *bool         `hcl:"file"`
	TTL          time.Duration `hcl:"-"`
	TTLHCL       string        `hcl:"ttl" json:"-"`
	ExtraKeysHCL []string      `hcl:",unusedKeys" json:"-"`
}

// -------------------------------------------------------------------------
// METHODS
// -------------------------------------------------------------------------

// Copy returns a deep copy of the block. A nil block copies to nil.
// The copy shares no slice or pointer with the original.
func (c *WorkloadIdentityConfig) Copy() *WorkloadIdentityConfig {
	if c == nil {
		return nil
	}
	nc := *c
	nc.Audience = slices.Clone(c.Audience)
	nc.Env = pointer.Copy(c.Env)
	nc.File = pointer.Copy(c.File)
	nc.ExtraKeysHCL = slices.Clone(c.ExtraKeysHCL)
	return &nc
}

// Equal reports whether two blocks hold the same settings. Two nil blocks are
// equal, and unknown keys are not compared.
func (c *WorkloadIdentityConfig) Equal(o *WorkloadIdentityConfig) bool {
	if c == nil || o == nil {
		return c == o
	}
	switch {
	case !slices.Equal(c.Audience, o.Audience):
		return false
	case !pointer.Eq(c.Env, o.Env):
		return false
	case !pointer.Eq(c.File, o.File):
		return false
	case c.TTL != o.TTL:
		return false
	case c.TTLHCL != o.TTLHCL:
		return false
	}
	return true
}

// Merge returns c with every field that b sets taken from b, the way a later
// config file overrides an earlier one. Either side may be nil.
func (c *WorkloadIdentityConfig) Merge(b *WorkloadIdentityConfig) *WorkloadIdentityConfig {
	if c == nil {
		return b.Copy()
	}
	result := c.Copy()
	if b == nil {
		return result
	}
	if len(b.Audience) > 0 {
		result.Audience = slices.Clone(b.Audience)
	}
	if b.Env != nil {
		result.Env = pointer.Copy(b.Env)
	}
	if b.File != nil {
		result.File = pointer.Copy(b.File)
	}
	if b.TTL != 0 {
		result.TTL = b.TTL
	}
	if b.TTLHCL != "" {
		result.TTLHCL = b.TTLHCL
	}
	return result
}

// WorkloadIdentity converts the block into the named identity the servers add
// to a task or a Consul service. Unset env and file are false.
func (c *WorkloadIdentityConfig) WorkloadIdentity(name string) *structs.WorkloadIdentity {
	return &structs.WorkloadIdentity{
		Name:     name,
		Audience: slices.Clone(c.Audience),
		Env:      c.Env != nil && *c.Env,
		File:     c.File != nil && *c.File,
		TTL:      c.TTL,
	}
}
