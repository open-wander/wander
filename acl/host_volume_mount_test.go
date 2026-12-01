// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"slices"
	"sync"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// The host_volume block grants the mount capabilities of one volume name. The
// policy shorthand expands to mount-readonly for read and to both mount
// capabilities for write, deny stands alone, and explicit capabilities are
// kept as written: mount-readwrite does not bring mount-readonly with it.
func TestHostVolumeMountCapabilities(t *testing.T) {
	ci.Parallel(t)

	const (
		ro = HostVolumeCapabilityMountReadOnly
		rw = HostVolumeCapabilityMountReadWrite
	)

	cases := []struct {
		name     string
		policies []string
		mgmt     bool
		want     []string // mount capabilities allowed on data-a
	}{
		{name: "no policy"},
		{name: "management", mgmt: true, want: []string{ro, rw}},
		{name: "read shorthand", policies: []string{`host_volume "data-a" { policy = "read" }`}, want: []string{ro}},
		{name: "write shorthand", policies: []string{`host_volume "data-a" { policy = "write" }`}, want: []string{ro, rw}},
		{name: "deny shorthand", policies: []string{`host_volume "data-a" { policy = "deny" }`}},
		{name: "scale shorthand is not a volume policy", policies: []string{`host_volume "data-a" { policy = "scale" }`}},
		{name: "mount-readonly", policies: []string{`host_volume "data-a" { capabilities = ["mount-readonly"] }`}, want: []string{ro}},
		{name: "mount-readwrite alone", policies: []string{`host_volume "data-a" { capabilities = ["mount-readwrite"] }`}, want: []string{rw}},
		{name: "both capabilities", policies: []string{`host_volume "data-a" { capabilities = ["mount-readonly", "mount-readwrite"] }`}, want: []string{ro, rw}},
		{name: "read shorthand plus mount-readwrite", policies: []string{`host_volume "data-a" { policy = "read" capabilities = ["mount-readwrite"] }`}, want: []string{ro, rw}},
		{name: "deny capability with write", policies: []string{`host_volume "data-a" { policy = "write" capabilities = ["deny"] }`}},
		{
			name: "deny in one policy beats write in another",
			policies: []string{
				`host_volume "data-a" { policy = "write" }`,
				`host_volume "data-a" { policy = "deny" }`,
			},
		},
		{
			name: "deny first still beats write in a later policy",
			policies: []string{
				`host_volume "data-a" { policy = "deny" }`,
				`host_volume "data-a" { policy = "write" }`,
			},
		},
		{
			name: "two policies are unioned",
			policies: []string{
				`host_volume "data-a" { capabilities = ["mount-readonly"] }`,
				`host_volume "data-a" { capabilities = ["mount-readwrite"] }`,
			},
			want: []string{ro, rw},
		},
		{name: "another volume", policies: []string{`host_volume "data-b" { policy = "write" }`}},
		{name: "namespace write grants no mount", policies: []string{`namespace "default" { policy = "write" }`}},
		{
			name:     "namespace host-volume-write grants no mount",
			policies: []string{`namespace "default" { capabilities = ["host-volume-write"] }`},
		},
		{name: "glob", policies: []string{`host_volume "data-*" { policy = "read" }`}, want: []string{ro}},
		{name: "glob does not reach another prefix", policies: []string{`host_volume "other-*" { policy = "write" }`}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var policies []*Policy
			for _, raw := range tc.policies {
				p, err := Parse(raw)
				must.NoError(t, err)
				policies = append(policies, p)
			}
			a, err := NewACL(tc.mgmt, policies)
			must.NoError(t, err)

			for _, op := range []string{ro, rw} {
				must.Eq(t, slices.Contains(tc.want, op), a.AllowHostVolumeOperation("data-a", op), must.Sprintf("op %s", op))
			}
		})
	}
}

// A volume name is checked against the policy as the job writes it in source.
// The index suffix of a per_alloc volume cannot be written in a policy, so a
// policy can never name one allocation's volume apart from its siblings.
func TestHostVolumeMount_NameRules(t *testing.T) {
	ci.Parallel(t)

	for _, name := range []string{"data-a[0]", "data-a[", "data_a", "data a", "data/a", ""} {
		_, err := Parse(`host_volume "` + name + `" { policy = "write" }`)
		must.Error(t, err, must.Sprintf("name %q", name))
	}

	for _, name := range []string{"data-a", "Data-A-1", "data-*", "*"} {
		_, err := Parse(`host_volume "` + name + `" { policy = "write" }`)
		must.NoError(t, err, must.Sprintf("name %q", name))
	}

	// Only the two mount capabilities and deny are known in the block.
	_, err := Parse(`host_volume "data-a" { capabilities = ["mount-write"] }`)
	must.ErrorContains(t, err, "Invalid host volume capability 'mount-write'")
	_, err = Parse(`host_volume "data-a" { policy = "synthetic" }`)
	must.ErrorContains(t, err, "Invalid host volume policy")

	// The mount check uses the source, so the policy on it governs the
	// request whether or not it is per_alloc.
	p, err := Parse(`host_volume "data-a" { policy = "read" }`)
	must.NoError(t, err)
	a, err := NewACL(false, []*Policy{p})
	must.NoError(t, err)
	must.True(t, a.AllowHostVolumeOperation("data-a", HostVolumeCapabilityMountReadOnly))
	must.False(t, a.AllowHostVolumeOperation("data-a[0]", HostVolumeCapabilityMountReadOnly))
}

// Policies given for parsing are read and never changed afterwards, so the
// compiled ACL answers concurrent checks alike.
func TestHostVolumeMount_ConcurrentChecks(t *testing.T) {
	ci.Parallel(t)

	p, err := Parse(`
namespace "team-*" { capabilities = ["host-volume-create"] }
host_volume "data-*" { policy = "read" }
host_volume "data-a" { policy = "deny" }
`)
	must.NoError(t, err)
	a, err := NewACL(false, []*Policy{p})
	must.NoError(t, err)

	var wg sync.WaitGroup
	failures := make(chan string, 64)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !a.AllowNamespaceOperation("team-a", NamespaceCapabilityHostVolumeRead) {
				failures <- "implied read refused"
			}
			if a.AllowNamespaceOperation("team-a", NamespaceCapabilityHostVolumeDelete) {
				failures <- "delete allowed"
			}
			if !a.AllowHostVolumeOperation("data-b", HostVolumeCapabilityMountReadOnly) {
				failures <- "glob mount refused"
			}
			if a.AllowHostVolumeOperation("data-a", HostVolumeCapabilityMountReadOnly) {
				failures <- "denied volume allowed"
			}
		}()
	}
	wg.Wait()
	close(failures)
	for f := range failures {
		t.Error(f)
	}
}
