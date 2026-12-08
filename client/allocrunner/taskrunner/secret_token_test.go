// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secret Token File Tests
//
// Project: Wander
//
// Covers writing a hook's token to the task's private and secrets directories
// and reading it back after a client restart.
// -------------------------------------------------------------------------------

package taskrunner

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// WRITE
// -------------------------------------------------------------------------

// TestSecretTokenFile_Write writes a token with and without the secrets copy,
// and for a task with no private directory. The private copy is 0600, the
// secrets copy 0644, and a task without a private directory gets only the
// secrets copy.
func TestSecretTokenFile_Write(t *testing.T) {
	ci.Parallel(t)

	dir := t.TempDir()
	private := filepath.Join(dir, "private")
	secrets := filepath.Join(dir, "secrets")
	must.NoError(t, os.MkdirAll(private, 0o700))
	must.NoError(t, os.MkdirAll(secrets, 0o777))
	f := secretTokenFile{privatePath: filepath.Join(private, "vault_token"), secretsPath: filepath.Join(secrets, "vault_token")}

	must.NoError(t, f.write("token-a", true))
	for path, mode := range map[string]os.FileMode{f.privatePath: 0o600, f.secretsPath: 0o644} {
		info, err := os.Stat(path)
		must.NoError(t, err)
		must.Eq(t, mode, info.Mode().Perm(), must.Sprintf("mode of %s", path))
		b, err := os.ReadFile(path)
		must.NoError(t, err)
		must.Eq(t, "token-a", string(b))
	}

	must.NoError(t, os.Remove(f.secretsPath))
	must.NoError(t, f.write("token-b", false))
	_, err := os.Stat(f.secretsPath)
	must.True(t, errors.Is(err, fs.ErrNotExist))

	old := secretTokenFile{privatePath: filepath.Join(dir, "missing", "vault_token"), secretsPath: filepath.Join(secrets, "old_token")}
	must.NoError(t, old.write("token-c", false))
	b, err := os.ReadFile(old.secretsPath)
	must.NoError(t, err)
	must.Eq(t, "token-c", string(b))
}

// -------------------------------------------------------------------------
// RECOVER
// -------------------------------------------------------------------------

// TestSecretTokenFile_Recover reads tokens back with both copies, only the
// secrets copy, and neither. The private copy wins, the secrets copy is the
// fallback, and no copy gives an empty token.
func TestSecretTokenFile_Recover(t *testing.T) {
	ci.Parallel(t)

	dir := t.TempDir()
	f := secretTokenFile{privatePath: filepath.Join(dir, "private_token"), secretsPath: filepath.Join(dir, "secrets_token")}

	token, err := f.recover()
	must.NoError(t, err)
	must.Eq(t, "", token)

	must.NoError(t, os.WriteFile(f.secretsPath, []byte("from-secrets"), 0o600))
	token, err = f.recover()
	must.NoError(t, err)
	must.Eq(t, "from-secrets", token)

	must.NoError(t, os.WriteFile(f.privatePath, []byte("from-private"), 0o600))
	token, err = f.recover()
	must.NoError(t, err)
	must.Eq(t, "from-private", token)
}
