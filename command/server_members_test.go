// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/command/agent"
	"github.com/open-wander/wander/version"
	"github.com/shoenig/test/must"
)

func TestServerMembersCommand_Implements(t *testing.T) {
	ci.Parallel(t)
	var _ cli.Command = &ServerMembersCommand{}
}

func TestServerMembersCommand_Run(t *testing.T) {
	ci.Parallel(t)
	srv, client, url := testServer(t, false, nil)
	defer srv.Shutdown()

	ui := cli.NewMockUi()
	cmd := &ServerMembersCommand{Ui: ui}

	// Get our own node name
	name, err := client.Agent().NodeName()
	must.NoError(t, err)

	// Query the members
	code := cmd.Run([]string{"-address=" + url})

	if out := ui.OutputWriter.String(); !strings.Contains(out, name) {
		t.Fatalf("expected %q in output, got: %s", name, out)
	}
	ui.OutputWriter.Reset()

	// Query members with verbose output
	code = cmd.Run([]string{"-address=" + url, "-verbose"})
	must.Zero(t, code)

	// Still support previous detailed flag
	code = cmd.Run([]string{"-address=" + url, "-detailed"})
	must.Zero(t, code)

	must.StrContains(t, ui.OutputWriter.String(), "Tags")

	ui.OutputWriter.Reset()

	// List json
	code = cmd.Run([]string{"-address=" + url, "-json"})
	must.Zero(t, code)

	outJson := []api.AgentMember{}
	err = json.Unmarshal(ui.OutputWriter.Bytes(), &outJson)
	must.NoError(t, err)

	ui.OutputWriter.Reset()

	// Go template to format the output
	code = cmd.Run([]string{"-address=" + url, "-t", "{{range .}}{{ .Status }}{{end}}"})
	must.Zero(t, code)

	out := ui.OutputWriter.String()
	must.StrContains(t, out, "alive")

	ui.ErrorWriter.Reset()
}

func TestMembersCommand_Fails(t *testing.T) {
	ci.Parallel(t)
	ui := cli.NewMockUi()
	cmd := &ServerMembersCommand{Ui: ui}

	// Fails on misuse
	code := cmd.Run([]string{"some", "bad", "args"})
	must.One(t, code)

	must.StrContains(t, ui.ErrorWriter.String(), commandErrorText(cmd))
	ui.ErrorWriter.Reset()

	// Fails on connection failure
	code = cmd.Run([]string{"-address=nope"})
	must.One(t, code)

	must.StrContains(t, ui.ErrorWriter.String(), "Error querying servers")
}

// Tests that a single server region that left should still
// not return an error and list other members in other regions
func TestServerMembersCommand_MultiRegion_Leave(t *testing.T) {
	ci.Parallel(t)

	config1 := func(c *agent.Config) {
		c.Region = "r1"
		c.Datacenter = "d1"
	}

	srv1, client1, url := testServer(t, false, config1)
	defer srv1.Shutdown()

	config2 := func(c *agent.Config) {
		c.Region = "r2"
		c.Datacenter = "d2"
	}

	srv2, _, _ := testServer(t, false, config2)
	defer srv2.Shutdown()

	// Join with srv1
	addr := fmt.Sprintf("127.0.0.1:%d",
		srv1.Agent.Server().GetConfig().SerfConfig.MemberlistConfig.BindPort)

	_, err := srv2.Agent.Server().Join([]string{addr})
	must.NoError(t, err)

	ui := cli.NewMockUi()
	cmd := &ServerMembersCommand{Ui: ui}

	// Get our own node name
	name, err := client1.Agent().NodeName()
	must.NoError(t, err)

	// Query the members
	code := cmd.Run([]string{"-address=" + url})
	must.Zero(t, code)

	must.StrContains(t, ui.OutputWriter.String(), name)
	ui.OutputWriter.Reset()

	// Make one of the servers leave
	srv2.Agent.Leave()

	// Query again, should still contain expected output
	code = cmd.Run([]string{"-address=" + url})
	must.Zero(t, code)

	must.StrContains(t, ui.OutputWriter.String(), name)
}

func TestServerMembers_WanderVersionColumn(t *testing.T) {
	ci.Parallel(t)

	const (
		defaultHeader = "Name|Address|Port|Status|Leader|Raft Version|Wander Version|Datacenter|Region"
		verboseHeader = "Name|Address|Port|Status|Leader|Protocol|Raft Version|Wander Version|Datacenter|Region|Tags"
	)

	cases := []struct {
		name string
		tags map[string]string
		want string
	}{
		{
			name: "wander version tag set",
			tags: map[string]string{"build": "1.6.5", version.WanderVersionTag: "0.3.0-dev"},
			want: "0.3.0-dev",
		},
		{
			name: "tag missing",
			tags: map[string]string{"build": "1.6.5"},
			want: version.UnknownWanderVersion,
		},
		{
			name: "tag empty",
			tags: map[string]string{"build": "1.6.5", version.WanderVersionTag: ""},
			want: version.UnknownWanderVersion,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			mem := []*api.AgentMember{{
				Name: "s1.global", Addr: "10.0.0.1", Port: 4648, Status: "alive",
				ProtocolCur: 2, Tags: tc.tags,
			}}
			leaders := map[string]string{}

			std := standardOutput(mem, leaders)
			must.Eq(t, defaultHeader, std[0])
			fields := strings.Split(std[1], "|")
			must.Len(t, 9, fields)
			must.Eq(t, tc.want, fields[6])
			must.StrNotContains(t, std[1], "1.6.5")

			verbose := verboseOutput(mem, leaders)
			must.Eq(t, verboseHeader, verbose[0])
			must.StrNotContains(t, verbose[0], "Build")
			vf := strings.Split(verbose[1], "|")
			must.Len(t, 11, vf)
			must.Eq(t, tc.want, vf[7])
			must.SliceContains(t, strings.Split(vf[10], ","), "build=1.6.5")
		})
	}
}

// TestServerMembers_AdmissionTagColumn checks that the admission configuration
// fingerprint is in the verbose tag dump, and that the tags are sorted so an
// operator can compare the same tag down the column across servers.
func TestServerMembers_AdmissionTagColumn(t *testing.T) {
	ci.Parallel(t)

	mem := []*api.AgentMember{{
		Name: "s1.global", Addr: "10.0.0.1", Port: 4648, Status: "alive",
		ProtocolCur: 2,
		Tags: map[string]string{
			"region":           "global",
			"dc":               "dc1",
			"build":            "1.6.5",
			"wander_admission": "a1b2c3d4e5f60718",
		},
	}}

	verbose := verboseOutput(mem, map[string]string{})
	fields := strings.Split(verbose[1], "|")
	tags := strings.Split(fields[len(fields)-1], ",")

	must.SliceContains(t, tags, "wander_admission=a1b2c3d4e5f60718")
	must.True(t, slices.IsSorted(tags))

	// A server with no controller configured carries no tag, which is how an
	// operator tells it from one configured differently.
	delete(mem[0].Tags, "wander_admission")
	verbose = verboseOutput(mem, map[string]string{})
	must.StrNotContains(t, verbose[1], "wander_admission")
}
