// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"testing"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/api"
)

// The UI answers a namespace capability check as the server's ACL does: an
// exact rule is used alone, otherwise the closest glob, and deny wins within
// the rule. A broader glob never adds a capability to a namespace that a more
// specific rule covers.
func TestUserPermissions_HasCapabilityMatchesServerACL(t *testing.T) {
	cases := []struct {
		name  string
		rules []string
		ns    string
		cap   string
		want  bool
	}{
		{"deny exact, glob grants", []string{
			`namespace "prod" { policy = "deny" }`,
			`namespace "*" { capabilities = ["host-volume-write"] }`,
		}, "prod", acl.NamespaceCapabilityHostVolumeWrite, false},
		{"glob grants elsewhere", []string{
			`namespace "prod" { policy = "deny" }`,
			`namespace "*" { capabilities = ["host-volume-write"] }`,
		}, "dev", acl.NamespaceCapabilityHostVolumeWrite, true},
		{"exact rule is used alone", []string{
			`namespace "prod" { capabilities = ["read-job"] }`,
			`namespace "*" { capabilities = ["submit-job"] }`,
		}, "prod", acl.NamespaceCapabilitySubmitJob, false},
		{"closest glob wins", []string{
			`namespace "prod-*" { policy = "deny" }`,
			`namespace "*" { capabilities = ["submit-job"] }`,
		}, "prod-a", acl.NamespaceCapabilitySubmitJob, false},
		{"deny in another policy for the same namespace", []string{
			`namespace "prod" { capabilities = ["submit-job"] }`,
			`namespace "prod" { capabilities = ["deny"] }`,
		}, "prod", acl.NamespaceCapabilitySubmitJob, false},
		{"capabilities of one rule merge across policies", []string{
			`namespace "prod" { capabilities = ["read-job"] }`,
			`namespace "prod" { capabilities = ["submit-job"] }`,
		}, "prod", acl.NamespaceCapabilitySubmitJob, true},
		{"no rule", []string{
			`namespace "prod" { capabilities = ["submit-job"] }`,
		}, "dev", acl.NamespaceCapabilitySubmitJob, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewUserPermissions(&ACLTokenInfo{
				Token:      &api.ACLToken{Type: "client"},
				IsValid:    true,
				ACLEnabled: true,
			})
			var policies []*acl.Policy
			for _, r := range tc.rules {
				if err := p.parsePolicy(&api.ACLPolicy{Rules: r}); err != nil {
					t.Fatal(err)
				}
				parsed, err := acl.Parse(r)
				if err != nil {
					t.Fatal(err)
				}
				policies = append(policies, parsed)
			}
			server, err := acl.NewACL(false, policies)
			if err != nil {
				t.Fatal(err)
			}
			if got := server.AllowNamespaceOperation(tc.ns, tc.cap); got != tc.want {
				t.Fatalf("server ACL: got %t, want %t", got, tc.want)
			}
			if got := p.HasCapability(tc.ns, tc.cap); got != tc.want {
				t.Fatalf("UI: got %t, want %t", got, tc.want)
			}
		})
	}
}
