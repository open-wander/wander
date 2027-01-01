// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// TestRPCConfig_Merge merges rpc blocks. A set dial_timeout overrides the
// earlier one, an explicit zero included, and an unset one keeps it.
func TestRPCConfig_Merge(t *testing.T) {
	ci.Parallel(t)

	five := RPCConfig{DialTimeout: new(5 * time.Second), DialTimeoutHCL: "5s"}
	three := RPCConfig{DialTimeout: new(3 * time.Second), DialTimeoutHCL: "3s"}
	zero := RPCConfig{DialTimeout: new(time.Duration(0)), DialTimeoutHCL: "0s"}

	cases := []struct {
		name string
		a, b RPCConfig
		exp  RPCConfig
	}{
		{name: "both unset", exp: RPCConfig{}},
		{name: "unset keeps", a: five, exp: five},
		{name: "set overrides", a: five, b: three, exp: three},
		{name: "zero overrides", a: five, b: zero, exp: zero},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.exp, tc.a.Merge(tc.b))
		})
	}
}

// TestRPCConfig_Copy changes a copy and checks the original is untouched.
func TestRPCConfig_Copy(t *testing.T) {
	ci.Parallel(t)

	orig := RPCConfig{DialTimeout: new(5 * time.Second), DialTimeoutHCL: "5s", ExtraKeysHCL: []string{"a"}}
	c := orig.Copy()
	must.Eq(t, orig, c)

	*c.DialTimeout = time.Second
	c.ExtraKeysHCL[0] = "b"
	must.Eq(t, 5*time.Second, *orig.DialTimeout)
	must.Eq(t, "a", orig.ExtraKeysHCL[0])
}
