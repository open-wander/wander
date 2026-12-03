// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/command/agent"
	"github.com/shoenig/test/must"
)

// A token with only host-volume-delete may delete and deregister host
// volumes from the CLI, as the API allows. It cannot read them, so the
// command works from the full ID and the server decides between delete and
// deregister.
func TestVolumeDelete_Host_DeleteOnlyToken(t *testing.T) {
	ci.Parallel(t)

	srv, client, url := testServer(t, true, func(c *agent.Config) { c.ACL.Enabled = true })
	defer srv.Shutdown()
	client.SetSecretID(srv.RootToken.SecretID)
	waitForNodes(t, client)
	nodes, _, err := client.Nodes().List(nil)
	must.NoError(t, err)
	nodeID := nodes[0].ID
	root := "-token=" + srv.RootToken.SecretID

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

	dirA, dirB := t.TempDir(), t.TempDir()
	for name, dir := range map[string]string{"data-a": dirA, "data-b": dirB} {
		ui := cli.NewMockUi()
		code := (&VolumeRegisterCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, root, spec(name, dir)})
		must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	}
	ui := cli.NewMockUi()
	code := (&VolumeCreateCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, root, spec("data-c", "")})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	idA, idB, idC := idOf("data-a"), idOf("data-b"), idOf("data-c")
	must.NotEq(t, "", idA)
	must.NotEq(t, "", idB)
	must.NotEq(t, "", idC)
	volC, _, err := client.HostVolumes().Info(idC, nil)
	must.NoError(t, err)
	pluginDir := filepath.Clean(volC.HostPath)

	_, err = client.ACLPolicies().Upsert(&api.ACLPolicy{
		Name:  "host-volume-delete-only",
		Rules: `namespace "default" { capabilities = ["host-volume-delete"] }`,
	}, nil)
	must.NoError(t, err)
	tok, _, err := client.ACLTokens().Create(&api.ACLToken{Type: "client", Policies: []string{"host-volume-delete-only"}}, nil)
	must.NoError(t, err)
	del := "-token=" + tok.SecretID

	// The token cannot read, as the test relies on.
	_, _, err = client.HostVolumes().Info(idA, &api.QueryOptions{AuthToken: tok.SecretID})
	must.ErrorContains(t, err, "403")

	t.Run("prefix is refused without a change", func(t *testing.T) {
		ui := hostUI("")
		cmd := &VolumeDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(false)}
		code := cmd.Run([]string{"-address=" + url, del, "-type", "host", "-y", idA[:8]})
		must.Eq(t, 1, code)
		must.StrContains(t, ui.ErrorWriter.String(), "full volume ID")
		must.Eq(t, idA, idOf("data-a"))
	})

	t.Run("delete of a registered volume deregisters it", func(t *testing.T) {
		ui := hostUI("y")
		cmd := &VolumeDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(true)}
		code := cmd.Run([]string{"-address=" + url, del, "-type", "host", idA})
		must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
		must.StrContains(t, ui.OutputWriter.String(), "[y/N]")
		must.StrContains(t, ui.OutputWriter.String(), "kept")
		must.Eq(t, "", idOf("data-a"))
		_, err := os.Stat(dirA)
		must.NoError(t, err)
	})

	t.Run("deregister", func(t *testing.T) {
		ui := hostUI("")
		cmd := &VolumeDeregisterCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(false)}
		code := cmd.Run([]string{"-address=" + url, del, "-type", "host", "-y", idB})
		must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
		must.Eq(t, "", idOf("data-b"))
		_, err := os.Stat(dirB)
		must.NoError(t, err)
	})

	t.Run("delete of a plugin volume", func(t *testing.T) {
		ui := hostUI("")
		cmd := &VolumeDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(false)}
		code := cmd.Run([]string{"-address=" + url, del, "-type", "host", "-y", idC})
		must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
		must.StrContains(t, ui.OutputWriter.String(), "Successfully deleted host volume")
		must.Eq(t, "", idOf("data-c"))
		_, err := os.Stat(pluginDir)
		must.True(t, os.IsNotExist(err))
	})
}

// Without read, the command sends no removal for an argument it cannot
// confirm is a full ID, and still asks before removing.
func TestVolumeDelete_Host_ReadRefused(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.hostListStatus = http.StatusForbidden
	ui := hostUI("")
	must.Eq(t, 1, runDelete(t, f, ui, false, "-type", "host", "-y", "aaaa1"))
	must.StrContains(t, ui.ErrorWriter.String(), "full volume ID")
	must.SliceEmpty(t, f.mutations())

	// No terminal and no -y: refused before anything is sent.
	ui = hostUI("")
	must.Eq(t, 1, runDelete(t, f, ui, false, "-type", "host", hostIDPlugin))
	must.SliceEmpty(t, f.mutations())

	// A no answer sends nothing.
	ui = hostUI("n")
	must.Eq(t, 0, runDeregister(t, f, ui, true, "-type", "host", hostIDRegistered))
	must.SliceEmpty(t, f.mutations())
	must.StrContains(t, ui.OutputWriter.String(), hostIDRegistered)

	ui = hostUI("")
	must.Eq(t, 0, runDelete(t, f, ui, false, "-type", "host", "-y", hostIDPlugin))
	muts := f.mutations()
	must.Len(t, 1, muts)
	must.Eq(t, "/v1/volume/host/"+hostIDPlugin+"/delete", muts[0].Path)
}
