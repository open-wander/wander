// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	"github.com/open-wander/wander/nomad/structs"
)

// Statically assert the stats hook implements the expected interfaces
var _ interfaces.TaskPrestartHook = (*vaultHook)(nil)
var _ interfaces.TaskStopHook = (*vaultHook)(nil)
var _ interfaces.ShutdownHook = (*vaultHook)(nil)

// TestVaultHook_writeToken_ReplacesAtomically writes a Vault token, opens the
// secrets token file, and writes a second token. The open handle must still
// read the first token, because the new file replaces the old one instead of
// overwriting it in place.
func TestVaultHook_writeToken_ReplacesAtomically(t *testing.T) {
	ci.Parallel(t)

	h := &vaultHook{
		vaultBlock:          &structs.Vault{},
		privateDirTokenPath: filepath.Join(t.TempDir(), vaultTokenFile),
		secretsDirTokenPath: filepath.Join(t.TempDir(), vaultTokenFile),
	}
	must.NoError(t, h.writeToken("first-token"))

	open, err := os.Open(h.secretsDirTokenPath)
	must.NoError(t, err)
	defer open.Close()

	must.NoError(t, h.writeToken("second-token"))

	old, err := io.ReadAll(open)
	must.NoError(t, err)
	must.Eq(t, "first-token", string(old))

	current, err := os.ReadFile(h.secretsDirTokenPath)
	must.NoError(t, err)
	must.Eq(t, "second-token", string(current))
}
