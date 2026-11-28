// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"net/http"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func withOrphans(f *fakeHostOps) *fakeHostOps {
	f.orphans = []*api.HostVolumeOrphan{
		{NodeID: "node-1111", VolumeID: hostIDPlugin, Name: "data-a", Namespace: "default"},
		{NodeID: "node-2222", VolumeID: hostIDOther, Name: "data-c", Namespace: "ns-c"},
	}
	return f
}

func runOrphanList(t *testing.T, f *fakeHostOps, args ...string) (int, *cli.MockUi) {
	t.Helper()
	ui := cli.NewMockUi()
	cmd := &VolumeOrphanListCommand{Meta: Meta{Ui: ui}}
	return cmd.Run(append([]string{"-address=" + f.URL}, args...)), ui
}

func runOrphanDelete(t *testing.T, f *fakeHostOps, ui *cli.MockUi, term bool, args ...string) int {
	t.Helper()
	cmd := &VolumeOrphanDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(term)}
	return cmd.Run(append([]string{"-address=" + f.URL}, args...))
}

func TestVolumeOrphanList(t *testing.T) {
	ci.Parallel(t)

	f := withOrphans(newFakeHostOps(t))
	code, ui := runOrphanList(t, f)
	must.Eq(t, 0, code)
	out := ui.OutputWriter.String()
	must.StrContains(t, out, "Node ID")
	must.StrContains(t, out, "Volume ID")
	must.StrContains(t, out, "Name")
	must.StrContains(t, out, "Namespace")
	must.StrContains(t, out, "data-a")
	must.StrNotContains(t, out, "data-c")
	must.Eq(t, "", f.reads("/v1/volumes/host/orphans")[0].Query.Get("node_id"))

	code, ui = runOrphanList(t, f, "-namespace", "*")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "data-c")

	code, ui = runOrphanList(t, f, "-namespace", "*", "-node", "node-2222")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "data-c")
	must.StrNotContains(t, ui.OutputWriter.String(), "data-a")
	calls := f.reads("/v1/volumes/host/orphans")
	must.Eq(t, "node-2222", calls[len(calls)-1].Query.Get("node_id"))

	code, ui = runOrphanList(t, f, "extra")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "takes no arguments")
}

func TestVolumeOrphanList_Empty(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runOrphanList(t, f)
	must.Eq(t, 0, code)
	must.Eq(t, "No orphaned host volumes found.\n", ui.OutputWriter.String())
}

func TestVolumeOrphanDelete_ModeIsRequired(t *testing.T) {
	ci.Parallel(t)

	f := withOrphans(newFakeHostOps(t))
	for name, args := range map[string][]string{
		"missing": {"-y", "node-1111", hostIDPlugin},
		"unknown": {"-y", "-mode", "LEAK-MODE", "node-1111", hostIDPlugin},
		"empty":   {"-y", "-mode=", "node-1111", hostIDPlugin},
	} {
		t.Run(name, func(t *testing.T) {
			ui := hostUI("")
			must.Eq(t, 1, runOrphanDelete(t, f, ui, false, args...))
			must.StrContains(t, ui.ErrorWriter.String(), `Mode must be "delete" or "forget"`)
			must.StrNotContains(t, ui.ErrorWriter.String(), "LEAK-MODE")
			must.SliceEmpty(t, f.calls)
		})
	}

	ui := hostUI("")
	must.Eq(t, 1, runOrphanDelete(t, f, ui, false, "-y", "-mode", "delete", "node-1111"))
	must.StrContains(t, ui.ErrorWriter.String(), "takes two arguments")
	must.SliceEmpty(t, f.calls)
}

func TestVolumeOrphanDelete_Modes(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		mode    string
		consume string
		out     string
	}{
		{"delete", "through the plugin", "Deleted orphaned host volume"},
		{"forget", "directory is kept", "Forgot orphaned host volume"},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			f := withOrphans(newFakeHostOps(t))
			ui := hostUI("y")
			code := runOrphanDelete(t, f, ui, true, "-mode="+tc.mode, "node-1111", hostIDPlugin)
			must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
			out := ui.OutputWriter.String()
			must.StrContains(t, out, "node-1111")
			must.StrContains(t, out, hostIDPlugin)
			must.StrContains(t, out, tc.consume)
			must.StrContains(t, out, "[y/N]")
			must.StrContains(t, out, tc.out)

			muts := f.mutations()
			must.Len(t, 1, muts)
			must.Eq(t, http.MethodDelete, muts[0].Method)
			must.Eq(t, "/v1/volume/host/orphan/node-1111/"+hostIDPlugin, muts[0].Path)
			must.Eq(t, tc.mode, muts[0].Query.Get("mode"))
		})
	}
}

func TestVolumeOrphanDelete_Confirmation(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		term    bool
		answer  string
		args    []string
		code    int
		mutated bool
	}{
		{"no terminal no -y", false, "", nil, 1, false},
		{"-y no terminal", false, "", []string{"-y"}, 0, true},
		{"terminal y", true, "y", nil, 0, true},
		{"terminal n", true, "n", nil, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := withOrphans(newFakeHostOps(t))
			ui := hostUI(tc.answer)
			args := append([]string{"-mode", "forget"}, tc.args...)
			code := runOrphanDelete(t, f, ui, tc.term, append(args, "node-1111", hostIDPlugin)...)
			must.Eq(t, tc.code, code)
			must.Eq(t, tc.mutated, len(f.mutations()) == 1)
		})
	}
}

func TestVolumeOrphanDelete_ServerErrorAndNamespace(t *testing.T) {
	ci.Parallel(t)

	f := withOrphans(newFakeHostOps(t))
	f.mutateStatus, f.mutateBody = http.StatusNotFound, "orphan not found"
	ui := hostUI("")
	code := runOrphanDelete(t, f, ui, false, "-y", "-mode", "delete", "-namespace", "ns-c", "node-2222", hostIDOther)
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error removing orphaned volume:")
	must.StrContains(t, ui.ErrorWriter.String(), "orphan not found")
	must.Eq(t, "ns-c", f.mutations()[0].Query.Get("namespace"))
}

// The removal uses the namespace of the client and the server refuses the
// wildcard, so the command refuses it before any request or prompt.
func TestVolumeOrphanDelete_WildcardNamespaceRefused(t *testing.T) {
	ci.Parallel(t)

	for _, args := range [][]string{
		{"-y", "-mode", "delete", "-namespace", "*"},
		{"-mode", "forget", "-namespace=*"},
	} {
		f := withOrphans(newFakeHostOps(t))
		ui := hostUI("y")
		code := runOrphanDelete(t, f, ui, true, append(args, "node-1111", hostIDPlugin)...)
		must.Eq(t, 1, code)
		must.Eq(t, "An orphaned volume cannot be removed in the wildcard namespace. Use -namespace to give the namespace of the volume.\n", ui.ErrorWriter.String())
		must.Eq(t, "", ui.OutputWriter.String(), must.Sprint("no summary and no prompt"))
		must.SliceEmpty(t, f.calls)
	}
}

// An agent that advertises no unknown volume has no orphans, so the list is
// the only orphan workflow a real agent covers here; removal is covered
// against the fake server.
func TestVolumeOrphan_RealAgent(t *testing.T) {
	ci.Parallel(t)

	_, client, url := testServer(t, true, nil)
	waitForNodes(t, client)

	ui := cli.NewMockUi()
	code := (&VolumeOrphanListCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	must.Eq(t, "No orphaned host volumes found.\n", ui.OutputWriter.String())

	// The real server refuses an unknown node and the text is passed on.
	ui = cli.NewMockUi()
	code = (&VolumeOrphanDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(false)}).Run(
		[]string{"-address=" + url, "-y", "-mode", "forget", "node-x", "volume-x"})
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error removing orphaned volume:")
}

func TestVolumeHostCommands_AreRegisteredWithHelp(t *testing.T) {
	ci.Parallel(t)

	ui := cli.NewMockUi()
	cmds := Commands(&Meta{Ui: ui}, nil)
	for _, name := range []string{
		"volume claim", "volume claim list", "volume claim delete",
		"volume orphan", "volume orphan list", "volume orphan delete",
	} {
		factory, ok := cmds[name]
		must.True(t, ok, must.Sprintf("%s is registered", name))
		cmd, err := factory()
		must.NoError(t, err)
		must.NotEq(t, "", cmd.Synopsis())
		must.StrContains(t, cmd.Help(), "Usage: nomad volume "+name[len("volume "):])
	}

	for name, parent := range map[string]cli.Command{
		"claim":  &VolumeClaimCommand{},
		"orphan": &VolumeOrphanCommand{},
	} {
		must.Eq(t, cli.RunResultHelp, parent.Run(nil), must.Sprint(name))
	}
	help := (&VolumeCommand{}).Help()
	must.StrContains(t, help, "volume claim list")
	must.StrContains(t, help, "volume orphan list")
}
