// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// RPC Config
//
// Project: Wander
//
// The agent's rpc block, which tunes the RPC connections an agent opens to
// other agents. Only dial_timeout is supported.
// -------------------------------------------------------------------------------

package config

import (
	"slices"
	"time"

	"github.com/open-wander/wander/helper/pointer"
)

// -------------------------------------------------------------------------
// TYPES
// -------------------------------------------------------------------------

// RPCConfig is the rpc block in the agent config. DialTimeout is parsed from
// DialTimeoutHCL after decoding and is nil when unset. The connection pool
// treats nil, zero and negative values alike as its default.
type RPCConfig struct {
	DialTimeout    *time.Duration `hcl:"-"`
	DialTimeoutHCL string         `hcl:"dial_timeout" json:"-"`
	ExtraKeysHCL   []string       `hcl:",unusedKeys" json:"-"`
}

// -------------------------------------------------------------------------
// METHODS
// -------------------------------------------------------------------------

// Merge returns a copy of c with the fields set in o taking precedence. An
// explicit zero in o still overrides an earlier value, which is why
// DialTimeout is a pointer.
func (c RPCConfig) Merge(o RPCConfig) RPCConfig {
	m := c.Copy()
	if o.DialTimeout != nil {
		m.DialTimeout = pointer.Copy(o.DialTimeout)
		m.DialTimeoutHCL = o.DialTimeoutHCL
	}
	return m
}

// Copy returns a deep copy that shares no pointer or slice with c.
func (c RPCConfig) Copy() RPCConfig {
	nc := c
	nc.DialTimeout = pointer.Copy(c.DialTimeout)
	nc.ExtraKeysHCL = slices.Clone(c.ExtraKeysHCL)
	return nc
}
