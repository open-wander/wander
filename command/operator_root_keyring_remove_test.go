// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Root Keyring Remove Command Tests
//
// Project: Wander
//
// Tests for removing a root key that still encrypts a variable, with and
// without the -force flag.
// -------------------------------------------------------------------------------

package command

import (
	"testing"

	"github.com/mitchellh/cli"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
)

// -------------------------------------------------------------------------
// REMOVE
// -------------------------------------------------------------------------

// TestOperatorRootKeyringRemoveCommand_Force stores a variable, rotates the
// keyring, and removes the key that encrypts the variable. The command must
// fail without -force and remove the key with it.
func TestOperatorRootKeyringRemoveCommand_Force(t *testing.T) {
	ci.Parallel(t)
	srv, client, addr := testServer(t, false, nil)
	defer srv.Shutdown()

	keys, _, err := client.Keyring().List(nil)
	must.NoError(t, err)
	must.Len(t, 1, keys)
	usedKeyID := keys[0].KeyID

	v := api.NewVariable("keyring/force")
	v.Items = api.VariableItems{"k": "v"}
	_, _, err = client.Variables().Create(v, nil)
	must.NoError(t, err)
	_, _, err = client.Keyring().Rotate(nil, nil)
	must.NoError(t, err)

	ui := cli.NewMockUi()
	cmd := &OperatorRootKeyringRemoveCommand{Meta: Meta{Ui: ui}}
	must.Eq(t, 1, cmd.Run([]string{"-address=" + addr, usedKeyID}))
	must.StrContains(t, ui.ErrorWriter.String(), "root key is in use")

	ui = cli.NewMockUi()
	cmd = &OperatorRootKeyringRemoveCommand{Meta: Meta{Ui: ui}}
	must.Eq(t, 0, cmd.Run([]string{"-address=" + addr, "-force", usedKeyID}))
	must.StrContains(t, ui.OutputWriter.String(), "Removed encryption key "+usedKeyID)
}
