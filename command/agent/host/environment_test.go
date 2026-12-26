// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package host

import (
	"testing"

	"github.com/shoenig/test/must"
)

func TestEnvironment_Redaction(t *testing.T) {
	cases := []struct {
		name, value, want string
	}{
		{"VAULT_TOKEN", "shh", "<redacted>"},
		{"aws_secret_access_key", "shh", "<redacted>"},
		{"aws_access_key_id", "shh", "<redacted>"},
		{"PGPASSWORD", "shh", "<redacted>"},
		{"SMTP_PASSWD", "shh", "<redacted>"},
		{"STRIPE_API_KEY", "shh", "<redacted>"},
		{"GOOGLE_CREDENTIALS", "shh", "<redacted>"},
		{"SIGNING_PRIVATE_KEY", "shh", "<redacted>"},
		{"CONSUL_HTTP_AUTH", "user:shh", "<redacted>"},
		{"HTTPS_PROXY", "http://user:shh@proxy:3128", "http://<redacted>@proxy:3128"},
		{"http_proxy", "user:shh@proxy:3128", "<redacted>@proxy:3128"},
		{"DATABASE_URL", "postgres://app:p@ss@db:5432/app?sslmode=require", "postgres://<redacted>@db:5432/app?sslmode=require"},
		{"NO_PROXY", "localhost,10.0.0.0/8", "localhost,10.0.0.0/8"},
		{"VAULT_ADDR", "https://vault:8200", "https://vault:8200"},
		{"SSH_AUTH_SOCK", "/run/agent.sock", "/run/agent.sock"},
		{"CONTACT", "ops@example.com", "ops@example.com"},
		{"PATH", "/usr/bin:/bin", "/usr/bin:/bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)
			must.EqOp(t, tc.want, environment()[tc.name])
		})
	}
}
