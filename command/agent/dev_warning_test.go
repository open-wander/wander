// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestDevExposureWarning(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name   string
		config *Config
		warn   bool
	}{
		{name: "dev on loopback", config: &Config{DevMode: true, BindAddr: "127.0.0.1"}},
		{name: "dev on IPv6 loopback", config: &Config{DevMode: true, BindAddr: "::1"}},
		{name: "dev on every interface", config: &Config{DevMode: true, BindAddr: "0.0.0.0"}, warn: true},
		{name: "dev on a network address", config: &Config{DevMode: true, BindAddr: "192.0.2.1"}, warn: true},
		{name: "HTTP address overrides bind", config: &Config{DevMode: true, BindAddr: "127.0.0.1", Addresses: &Addresses{HTTP: "0.0.0.0"}}, warn: true},
		{name: "RPC address beyond loopback", config: &Config{DevMode: true, BindAddr: "127.0.0.1", Addresses: &Addresses{HTTP: "127.0.0.1", RPC: "0.0.0.0"}}, warn: true},
		{name: "Serf address beyond loopback", config: &Config{DevMode: true, BindAddr: "127.0.0.1", Addresses: &Addresses{Serf: "192.0.2.1"}}, warn: true},
		{name: "every address overrides bind with loopback", config: &Config{DevMode: true, BindAddr: "0.0.0.0", Addresses: &Addresses{HTTP: "127.0.0.1", RPC: "127.0.0.1", Serf: "127.0.0.1"}}},
		{name: "list of loopback addresses", config: &Config{DevMode: true, BindAddr: "127.0.0.1", Addresses: &Addresses{HTTP: "127.0.0.1 ::1"}}},
		{name: "list with a network address", config: &Config{DevMode: true, BindAddr: "127.0.0.1", Addresses: &Addresses{HTTP: "127.0.0.1 192.0.2.1"}}, warn: true},
		{name: "no address", config: &Config{DevMode: true}, warn: true},
		{name: "dev with ACLs", config: &Config{DevMode: true, BindAddr: "0.0.0.0", ACL: &ACLConfig{Enabled: true}}},
		{name: "not dev mode", config: &Config{BindAddr: "0.0.0.0"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.warn, devExposureWarning(tc.config) != "")
		})
	}
}
