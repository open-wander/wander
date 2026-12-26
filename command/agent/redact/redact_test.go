// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package redact

import (
	"testing"

	"github.com/shoenig/test/must"
)

func TestJoinAddr(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{name: "address", in: "10.0.0.1:4648", want: "10.0.0.1:4648"},
		{
			name: "provider without credentials",
			in:   "provider=aws tag_key=role tag_value=server",
			want: "provider=aws tag_key=role tag_value=server",
		},
		{
			name: "cloud keys",
			in:   "provider=aws tag_key=role access_key_id=AKIA secret_access_key=shh session_token=tok",
			want: "provider=aws access_key_id=<redacted> secret_access_key=<redacted> session_token=<redacted> tag_key=role",
		},
		{name: "API token", in: "provider=digitalocean api_token=shh", want: "provider=digitalocean api_token=<redacted>"},
		{name: "quoted password", in: `provider=os password="s h h"`, want: "provider=os password=<redacted>"},
		{name: "API key", in: "provider=softlayer api_key=shh", want: "provider=softlayer api_key=<redacted>"},
		{name: "unreadable", in: `provider=os password="shh`, want: "provider=<redacted>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.EqOp(t, tc.want, JoinAddr(tc.in))
		})
	}
}

func TestUserPassword(t *testing.T) {
	must.EqOp(t, "", UserPassword(""))
	must.EqOp(t, "consul:<redacted>", UserPassword("consul:shh"))
	must.EqOp(t, "<redacted>", UserPassword("shh"))
}

func TestArgs(t *testing.T) {
	in := []string{
		"/usr/bin/wander", "agent", "-config", "/etc/wander.d",
		"-vault-token=shh", "--consul-token", "shh",
		"-consul-auth=user:shh", "-acl-replication-token", "shh",
		"-encrypt=shh", "-retry-join", "provider=digitalocean api_token=shh",
		"-join=10.0.0.1", "-vault-address=https://vault:8200", "-consul-token",
	}
	want := []string{
		"/usr/bin/wander", "agent", "-config", "/etc/wander.d",
		"-vault-token=<redacted>", "--consul-token", "<redacted>",
		"-consul-auth=user:<redacted>", "-acl-replication-token", "<redacted>",
		"-encrypt=<redacted>", "-retry-join", "provider=digitalocean api_token=<redacted>",
		"-join=10.0.0.1", "-vault-address=https://vault:8200", "-consul-token",
	}
	original := append([]string(nil), in...)

	must.Eq(t, want, Args(in))
	must.Eq(t, original, in)
}
