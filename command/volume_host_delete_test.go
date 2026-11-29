// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func runDelete(t *testing.T, f *fakeHostOps, ui *cli.MockUi, term bool, args ...string) int {
	t.Helper()
	cmd := &VolumeDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(term)}
	return cmd.Run(append([]string{"-address=" + f.URL}, args...))
}

func runDeregister(t *testing.T, f *fakeHostOps, ui *cli.MockUi, term bool, args ...string) int {
	t.Helper()
	cmd := &VolumeDeregisterCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(term)}
	return cmd.Run(append([]string{"-address=" + f.URL}, args...))
}

func TestVolumeDelete_Host_PluginVolumeIsDeleted(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	ui := hostUI("y")
	code := runDelete(t, f, ui, true, "-type", "host", "aaaa1")
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))

	out := ui.OutputWriter.String()
	// The prompt names the target and what will happen.
	must.StrContains(t, out, hostIDPlugin)
	must.StrContains(t, out, "data-a")
	must.StrContains(t, out, "plugin")
	must.StrContains(t, out, "[y/N]")
	must.StrNotContains(t, out, "/srv/synthetic-a", must.Sprint("the host path is never shown"))
	must.StrContains(t, out, "Successfully deleted host volume")

	muts := f.mutations()
	must.Len(t, 1, muts)
	must.Eq(t, http.MethodDelete, muts[0].Method)
	must.Eq(t, "/v1/volume/host/"+hostIDPlugin+"/delete", muts[0].Path)
	must.Eq(t, "", muts[0].Query.Get("force"))
	must.Eq(t, "default", muts[0].Query.Get("namespace"))
}

func TestVolumeDelete_Host_RegisteredVolumeIsDeregistered(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	ui := hostUI("y")
	code := runDelete(t, f, ui, true, "-type", "HOST", hostIDRegistered)
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	out := ui.OutputWriter.String()
	must.StrContains(t, out, "deregistered")
	must.StrContains(t, out, "directory")
	must.StrContains(t, out, "kept")

	muts := f.mutations()
	must.Len(t, 1, muts)
	must.Eq(t, "/v1/volume/host/"+hostIDRegistered+"/deregister", muts[0].Path)
}

func TestVolumeDelete_Host_ForceIsPassed(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code := runDelete(t, f, hostUI(""), false, "-type", "host", "-force", "-y", hostIDPlugin)
	must.Eq(t, 0, code)
	muts := f.mutations()
	must.Len(t, 1, muts)
	must.Eq(t, "true", muts[0].Query.Get("force"))

	ui := hostUI("y")
	f = newFakeHostOps(t)
	must.Eq(t, 0, runDelete(t, f, ui, true, "-type", "host", "-force", hostIDRegistered))
	must.Eq(t, "true", f.mutations()[0].Query.Get("force"))
	must.StrContains(t, ui.OutputWriter.String(), "force")
	// Force lifts only the wait for a node that is down; it never lifts an
	// in-use or claim refusal, so the summary must not suggest it does.
	must.StrContains(t, ui.OutputWriter.String(), "if the node is down, the server removes the volume without waiting for the client")
	must.StrNotContains(t, ui.OutputWriter.String(), "despite")
}

func TestVolumeDelete_Host_InUseRefusalIsPrintedAsReturned(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.mutateStatus, f.mutateBody = http.StatusConflict, "volume in use"
	ui := hostUI("")
	code := runDelete(t, f, ui, false, "-type", "host", "-y", hostIDPlugin)
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error deleting volume:")
	must.StrContains(t, ui.ErrorWriter.String(), "volume in use")
	must.StrNotContains(t, ui.OutputWriter.String(), "Successfully")
	must.StrNotContains(t, ui.ErrorWriter.String(), "/srv/")
}

func TestVolumeDelete_Host_Confirmation(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		term     bool
		answer   string
		args     []string
		wantCode int
		mutated  bool
		wantErr  string
	}{
		{"no terminal and no -y is refused", false, "", nil, 1, false, "-y"},
		{"-y without a terminal proceeds", false, "", []string{"-y"}, 0, true, ""},
		{"-y on a terminal does not prompt", true, "", []string{"-y"}, 0, true, ""},
		{"terminal y", true, "y", nil, 0, true, ""},
		{"terminal n", true, "n", nil, 0, false, ""},
		{"terminal empty answer", true, "", nil, 0, false, ""},
		{"terminal yes is not exact", true, "yes", nil, 0, false, ""},
		{"terminal other", true, "maybe", nil, 1, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHostOps(t)
			ui := hostUI(tc.answer)
			if tc.answer == "" && tc.term && len(tc.args) == 0 {
				ui.InputReader = strings.NewReader("\n")
			}
			args := append([]string{"-type", "host"}, tc.args...)
			code := runDelete(t, f, ui, tc.term, append(args, hostIDPlugin)...)
			must.Eq(t, tc.wantCode, code)
			must.Eq(t, tc.mutated, len(f.mutations()) == 1)
			if tc.wantErr != "" {
				must.StrContains(t, ui.ErrorWriter.String(), tc.wantErr)
			}
		})
	}
}

func TestVolumeDelete_Host_AmbiguousPrefixMutatesNothing(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	ui := hostUI("y")
	code := runDelete(t, f, ui, true, "-type", "host", "-y", "aaaa")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Prefix matched multiple volumes")
	must.StrContains(t, ui.ErrorWriter.String(), hostIDPlugin)
	must.StrContains(t, ui.ErrorWriter.String(), hostIDRegistered)
	must.SliceEmpty(t, f.mutations())

	code = runDelete(t, f, hostUI("y"), true, "-type", "host", "-y", "zzzz")
	must.Eq(t, 1, code)
	must.SliceEmpty(t, f.mutations())
}

func TestVolumeDelete_Host_UsesNamespaceOfTheVolume(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code := runDelete(t, f, hostUI(""), false, "-namespace", "*", "-type", "host", "-y", hostIDOther)
	must.Eq(t, 0, code)
	muts := f.mutations()
	must.Len(t, 1, muts)
	must.Eq(t, "ns-c", muts[0].Query.Get("namespace"))
}

func TestVolumeDelete_Host_UnknownOriginIsRefused(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.vols[0].Origin = ""
	ui := hostUI("")
	code := runDelete(t, f, ui, false, "-type", "host", "-y", hostIDPlugin)
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "origin is unknown")
	must.SliceEmpty(t, f.mutations())
}

func TestVolumeDelete_TypeAndCSIUnchanged(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	ui := hostUI("")
	code := runDelete(t, f, ui, false, "-type", "LEAK-TYPE", "vol-x")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), `Volume type must be "csi" or "host"`)
	must.StrNotContains(t, ui.ErrorWriter.String(), "LEAK-TYPE")
	must.SliceEmpty(t, f.calls)

	// -force has no meaning for CSI; a fixed text, nothing sent.
	ui = hostUI("")
	code = runDelete(t, f, ui, true, "-force", "vol-x")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "-force")
	must.SliceEmpty(t, f.calls)

	// The default path is CSI: no host request, no prompt, same output.
	f.mutateStatus = 0
	ui = hostUI("")
	code = runDelete(t, f, ui, true, "vol-x")
	must.Eq(t, 1, code, must.Sprint("the fake serves no CSI delete endpoint"))
	must.StrContains(t, ui.ErrorWriter.String(), "Error deleting volume:")
	for _, c := range f.calls {
		must.StrHasPrefix(t, "/v1/volume/csi/", c.Path)
	}
	must.StrNotContains(t, ui.OutputWriter.String(), "[y/N]")
}

func TestVolumeDeregister_Host(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	ui := hostUI("y")
	code := runDeregister(t, f, ui, true, "-type", "host", "aaaa2")
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	out := ui.OutputWriter.String()
	must.StrContains(t, out, hostIDRegistered)
	must.StrContains(t, out, "deregistered")
	must.StrContains(t, out, "kept")
	muts := f.mutations()
	must.Len(t, 1, muts)
	must.Eq(t, "/v1/volume/host/"+hostIDRegistered+"/deregister", muts[0].Path)
	must.Eq(t, "", muts[0].Query.Get("force"))

	f = newFakeHostOps(t)
	code = runDeregister(t, f, hostUI(""), false, "-type", "host", "-force", "-y", hostIDPlugin)
	must.Eq(t, 0, code)
	must.Eq(t, "/v1/volume/host/"+hostIDPlugin+"/deregister", f.mutations()[0].Path)
	must.Eq(t, "true", f.mutations()[0].Query.Get("force"))
}

func TestVolumeDeregister_Host_Refusals(t *testing.T) {
	ci.Parallel(t)

	// No terminal and no -y.
	f := newFakeHostOps(t)
	ui := hostUI("")
	must.Eq(t, 1, runDeregister(t, f, ui, false, "-type", "host", hostIDPlugin))
	must.StrContains(t, ui.ErrorWriter.String(), "-y")
	must.SliceEmpty(t, f.mutations())

	// A no answer.
	ui = hostUI("n")
	must.Eq(t, 0, runDeregister(t, f, ui, true, "-type", "host", hostIDPlugin))
	must.SliceEmpty(t, f.mutations())

	// Ambiguous prefix.
	ui = hostUI("y")
	must.Eq(t, 1, runDeregister(t, f, ui, true, "-type", "host", "-y", "aaaa"))
	must.StrContains(t, ui.ErrorWriter.String(), "Prefix matched multiple volumes")
	must.SliceEmpty(t, f.mutations())

	// In use: the server text.
	f.mutateStatus, f.mutateBody = http.StatusConflict, "volume in use"
	ui = hostUI("")
	must.Eq(t, 1, runDeregister(t, f, ui, false, "-type", "host", "-y", hostIDPlugin))
	must.StrContains(t, ui.ErrorWriter.String(), "volume in use")

	// Unknown type.
	ui = hostUI("")
	must.Eq(t, 1, runDeregister(t, f, ui, false, "-type", "LEAK-TYPE", "x"))
	must.StrNotContains(t, ui.ErrorWriter.String(), "LEAK-TYPE")
}

// The CSI deregister keeps its own -force prompt, whatever the terminal.
func TestVolumeDeregister_CSIForcePromptUnchanged(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Namespace: "default"}}
	ui := hostUI("n")
	code := runDeregister(t, f, ui, false, "-force", "csi-vol-1")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), `Are you sure you want to force deregister volume "csi-vol-1"? [y/N]`)
	must.StrContains(t, ui.OutputWriter.String(), "Cancelling volume deregister")
	must.SliceEmpty(t, f.mutations())
}

// TestVolumeDelete_Host_RealAgent deletes a plugin-created volume, deletes a
// registered one (the directory stays) and deregisters another, against a
// real agent.
func TestVolumeDelete_Host_RealAgent(t *testing.T) {
	ci.Parallel(t)

	_, client, url := testServer(t, true, nil)
	waitForNodes(t, client)
	nodes, _, err := client.Nodes().List(nil)
	must.NoError(t, err)
	nodeID := nodes[0].ID

	spec := func(name, hostPath string) string {
		return writeSpec(t, `
type      = "host"
name      = "`+name+`"
plugin_id = "mkdir"
node_id   = "`+nodeID+`"
host_path = "`+hostPath+`"
capability {
  access_mode     = "single-node-writer"
  attachment_mode = "file-system"
}
`)
	}
	idOf := func(name string) string {
		stubs, _, err := client.HostVolumes().List(nil, nil)
		must.NoError(t, err)
		for _, s := range stubs {
			if s.Name == name {
				return s.ID
			}
		}
		return ""
	}

	// Registered volumes: one removed with delete, one with deregister.
	dirA, dirB := t.TempDir(), t.TempDir()
	for name, dir := range map[string]string{"data-a": dirA, "data-b": dirB} {
		ui := cli.NewMockUi()
		code := (&VolumeRegisterCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, spec(name, dir)})
		must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	}
	idA, idB := idOf("data-a"), idOf("data-b")
	must.NotEq(t, "", idA)

	ui := hostUI("y")
	cmd := &VolumeDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(true)}
	code := cmd.Run([]string{"-address=" + url, "-type", "host", idA[:8]})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	must.StrContains(t, ui.OutputWriter.String(), "kept")
	must.Eq(t, "", idOf("data-a"))
	_, err = os.Stat(dirA)
	must.NoError(t, err, must.Sprint("the directory of a registered volume is kept"))

	ui = hostUI("")
	dereg := &VolumeDeregisterCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(false)}
	code = dereg.Run([]string{"-address=" + url, "-type", "host", "-y", idB})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	must.Eq(t, "", idOf("data-b"))
	_, err = os.Stat(dirB)
	must.NoError(t, err)

	// A plugin-created volume: the mkdir plugin makes the directory and the
	// delete removes it. The test waits for the volume to be ready.
	ui = cli.NewMockUi()
	code = (&VolumeCreateCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, spec("data-c", "")})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	idC := idOf("data-c")
	must.NotEq(t, "", idC)
	vol, _, err := client.HostVolumes().Info(idC, nil)
	must.NoError(t, err)
	must.True(t, vol.Origin == api.HostVolumeOriginPluginCreated)
	pluginDir := vol.HostPath
	must.NotEq(t, "", pluginDir)
	_, err = os.Stat(filepath.Clean(pluginDir))
	must.NoError(t, err, must.Sprint("the plugin made the directory"))

	ui = hostUI("y")
	cmd = &VolumeDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(true)}
	code = cmd.Run([]string{"-address=" + url, "-type", "host", idC})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	must.StrContains(t, ui.OutputWriter.String(), "Successfully deleted host volume")
	must.Eq(t, "", idOf("data-c"))
	_, err = os.Stat(filepath.Clean(pluginDir))
	must.True(t, os.IsNotExist(err), must.Sprint("the plugin removed the directory"))
}
