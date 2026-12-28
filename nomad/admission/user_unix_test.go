// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package admission

import (
	"os/exec"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
)

// TestSetPluginUser_NeverRoot is the one case that is refused outright rather
// than left to the operator: a controller reads every job in the region and
// runs code the server did not write.
func TestSetPluginUser_NeverRoot(t *testing.T) {
	ci.Parallel(t)

	cmd := exec.Command("/bin/true")
	err := setPluginUser(cmd, "root")
	must.Error(t, err)
	must.StrContains(t, err.Error(), "root")
	must.Nil(t, cmd.SysProcAttr)
}

func TestSetPluginUser_UnknownUser(t *testing.T) {
	ci.Parallel(t)

	cmd := exec.Command("/bin/true")
	err := setPluginUser(cmd, "no-such-user-exists-here")
	must.ErrorContains(t, err, "cannot look up user")
}

// TestPluginCredential_RefusesTheRootGroup covers the user a lookup cannot be
// faked for: one whose supplementary groups include 0. Such a user reads and
// writes whatever group 0 owns, which on a server is the agent's own
// configuration and its plugin directory.
func TestPluginCredential_RefusesTheRootGroup(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name   string
		uid    uint32
		gid    uint32
		groups []string
		err    string
	}{
		{
			name:   "a supplementary root group",
			uid:    1000,
			gid:    1000,
			groups: []string{"1000", "0"},
			err:    "member of group 0",
		},
		{
			name:   "the root group alone",
			uid:    1000,
			gid:    1000,
			groups: []string{"0"},
			err:    "member of group 0",
		},
		{
			name:   "a root uid",
			uid:    0,
			gid:    1000,
			groups: []string{"1000"},
			err:    "is root",
		},
		{
			name:   "a root primary group",
			uid:    1000,
			gid:    0,
			groups: []string{"1000"},
			err:    "is root",
		},
		{
			name:   "a group that is not a number",
			uid:    1000,
			gid:    1000,
			groups: []string{"wheel"},
			err:    "cannot parse a group",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			credential, err := pluginCredential("controller", tc.uid, tc.gid, tc.groups)
			must.ErrorContains(t, err, tc.err)
			must.Nil(t, credential)
		})
	}
}

func TestPluginCredential_OrdinaryUser(t *testing.T) {
	ci.Parallel(t)

	credential, err := pluginCredential("controller", 1000, 1000, []string{"1000", "27"})
	must.NoError(t, err)
	must.Eq(t, uint32(1000), credential.Uid)
	must.Eq(t, uint32(1000), credential.Gid)
	must.Eq(t, []uint32{1000, 27}, credential.Groups)
}
