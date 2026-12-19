// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"filippo.io/age"
	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/migrate"
	"github.com/open-wander/wander/helper/migrate/migratetest"
	"github.com/shoenig/test/must"
)

func TestOperatorMigrate_Implements(t *testing.T) {
	ci.Parallel(t)
	var _ cli.Command = &OperatorMigrateCommand{}
	var _ cli.Command = &OperatorMigrateExportCommand{}
	var _ cli.Command = &OperatorMigrateKeygenCommand{}
}

func TestOperatorMigrate_RegisteredWithHelp(t *testing.T) {
	ci.Parallel(t)

	cmds := Commands(&Meta{Ui: cli.NewMockUi()}, nil)
	for _, name := range []string{"operator migrate", "operator migrate export", "operator migrate keygen"} {
		factory, ok := cmds[name]
		must.True(t, ok, must.Sprintf("%s is registered", name))
		cmd, err := factory()
		must.NoError(t, err)
		must.NotEq(t, "", cmd.Synopsis())
		must.StrContains(t, cmd.Help(), "Usage: wander "+name)
	}
	must.Eq(t, cli.RunResultHelp, (&OperatorMigrateCommand{}).Run(nil))

	// Every flag the export accepts is documented and completed.
	export := &OperatorMigrateExportCommand{}
	help := export.Help()
	for flag := range export.AutocompleteFlags() {
		must.StrContains(t, help, "\n  "+flag, must.Sprintf("help documents %s", flag))
	}
	must.StrContains(t, help, EnvMigrateSourceToken)
	must.StrContains(t, help, EnvMigratePassphrase)
	must.StrNotContains(t, help, "-source-token=")
	keygen := &OperatorMigrateKeygenCommand{}
	for flag := range keygen.AutocompleteFlags() {
		must.StrContains(t, keygen.Help(), "\n  "+flag, must.Sprintf("keygen help documents %s", flag))
	}
}

// writeTokenFile writes the source token to a file with the given mode.
func writeTokenFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source-token")
	must.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	must.NoError(t, os.Chmod(path, mode))
	return path
}

func TestOperatorMigrateExport_FlagErrors(t *testing.T) {
	ci.Parallel(t)
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.age")
	must.NoError(t, os.WriteFile(existing, nil, 0o600))
	signKey, _, _ := signingKey(t)
	looseKey := filepath.Join(dir, "loose-sign.txt")
	_, err := migrate.WriteSigningKeyFile(looseKey)
	must.NoError(t, err)
	must.NoError(t, os.Chmod(looseKey, 0o644))
	looseToken := writeTokenFile(t, migratetest.Token, 0o644)
	emptyToken := writeTokenFile(t, " \n", 0o600)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"positional argument", []string{"-source-address=http://x", "-dry-run", "extra"}, "takes no arguments"},
		{"no source address", []string{"-out=" + filepath.Join(dir, "a.age")}, "-source-address option is required"},
		{"not a url", []string{"-source-address=nomad.example", "-dry-run"}, "must be an http or https URL"},
		{"user information", []string{"-source-address=https://user:pw@nomad.example", "-dry-run"}, "must not carry user information"},
		{"no out", []string{"-source-address=http://x"}, "-out option is required"},
		{"recipient and passphrase file", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "b.age"),
			"-recipient=age1x", "-passphrase-file=p"}, "cannot be used together"},
		{"existing out", []string{"-source-address=http://x", "-out=" + existing, "-recipient=age1x",
			"-sign-key=" + signKey}, "already exists"},
		{"missing directory", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "no", "c.age"),
			"-recipient=age1x", "-sign-key=" + signKey}, "does not exist"},
		{"bad recipient", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "d.age"),
			"-recipient=age1x", "-sign-key=" + signKey}, "invalid recipient"},
		{"recipient without signing key", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "e.age"),
			"-recipient=age1x"}, "requires -sign-key"},
		{"signing key readable by others", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "f.age"),
			"-recipient=age1x", "-sign-key=" + looseKey}, "chmod 600"},
		{"missing signing key", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "g.age"),
			"-recipient=age1x", "-sign-key=" + filepath.Join(dir, "none.txt")}, "Error reading the signing key"},
		{"token on the command line", []string{"-source-address=http://x", "-source-token=secret", "-dry-run"},
			"flag provided but not defined"},
		{"token file readable by others", []string{"-source-address=http://x", "-source-token-file=" + looseToken,
			"-dry-run"}, "readable by group or others"},
		{"empty token file", []string{"-source-address=http://x", "-source-token-file=" + emptyToken, "-dry-run"},
			"source token file is empty"},
		{"missing token file", []string{"-source-address=http://x", "-source-token-file=" + filepath.Join(dir, "none"),
			"-dry-run"}, "Error reading the source token file"},
		{"unknown flag", []string{"-address=http://x"}, "flag provided but not defined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ui := cli.NewMockUi()
			code := (&OperatorMigrateExportCommand{Meta: Meta{Ui: ui}}).Run(tc.args)
			must.Eq(t, 1, code)
			must.StrContains(t, ui.ErrorWriter.String(), tc.want)
			must.StrNotContains(t, ui.ErrorWriter.String(), "pw@")
			must.StrNotContains(t, ui.ErrorWriter.String(), migratetest.Token)
			must.StrNotContains(t, ui.ErrorWriter.String(), migrate.SigningKeyPrefix)
		})
	}
}

// The tests below set environment variables, so they do not run in parallel.

func TestOperatorMigrateExport_DryRunPrintsNoSecrets(t *testing.T) {
	src := migratetest.NewSource(t)
	t.Setenv(EnvMigrateSourceToken, migratetest.Token)
	t.Setenv(EnvMigratePassphrase, "")
	dir := t.TempDir()

	ui := cli.NewMockUi()
	code := (&OperatorMigrateExportCommand{Meta: Meta{Ui: ui}}).Run([]string{
		"-source-address=" + src.URL, "-dry-run", "-out=" + filepath.Join(dir, "x.age"),
	})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))

	out := ui.OutputWriter.String() + ui.ErrorWriter.String()
	for _, secret := range []string{
		migratetest.VariableValue, migratetest.CSISecretValue,
		migratetest.AccessorID, migratetest.SecretID, migratetest.Token,
	} {
		must.StrNotContains(t, out, secret)
	}
	must.StrContains(t, out, "Source version     = 2.0.6")
	must.StrContains(t, out, "Variables          = 1")
	must.StrContains(t, out, "CSI volumes whose secrets were not exported")
	must.StrContains(t, out, "csi-1")
	must.StrContains(t, out, "Dry run: nothing was written.")

	entries, err := os.ReadDir(dir)
	must.NoError(t, err)
	must.SliceEmpty(t, entries)
}

func TestOperatorMigrateExport_DryRunListsUnreadable(t *testing.T) {
	src := migratetest.NewSource(t)
	src.Routes["/v1/jobs?namespace=team"] = migratetest.Response{Status: 403}
	src.Routes["/v1/var/app/db?namespace=default"] = migratetest.Response{Status: 403}

	t.Setenv(EnvMigrateSourceToken, "not the token")
	// The file holds the token with the line ending an editor adds, and takes
	// precedence over the environment.
	tokenFile := writeTokenFile(t, "  "+migratetest.Token+"\n", 0o600)

	ui := cli.NewMockUi()
	code := (&OperatorMigrateExportCommand{Meta: Meta{Ui: ui}}).Run([]string{
		"-source-address=" + src.URL, "-source-token-file=" + tokenFile, "-dry-run",
	})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	out := ui.OutputWriter.String()
	must.StrContains(t, out, "Unreadable objects:")
	must.StrContains(t, out, "team")
	must.StrContains(t, out, "app/db")
	must.StrContains(t, out, "permission denied (HTTP 403)")
	must.StrNotContains(t, out, migratetest.VariableValue)
	must.StrNotContains(t, out, migratetest.Token)
}

// TestOperatorMigrateExport_EscapesSourceNames lists an unreadable variable
// whose path holds terminal escape sequences, a newline and a column
// separator, as a hostile source could return it.
func TestOperatorMigrateExport_EscapesSourceNames(t *testing.T) {
	src := migratetest.NewSource(t)
	t.Setenv(EnvMigrateSourceToken, migratetest.Token)
	src.Routes["/v1/vars?namespace=default"] = migratetest.Response{
		Body: `[{"Namespace":"default","Path":"app/\u001b[2K\u001b[1Gok|x\nfake line"}]`,
	}

	ui := cli.NewMockUi()
	code := (&OperatorMigrateExportCommand{Meta: Meta{Ui: ui}}).Run([]string{
		"-source-address=" + src.URL, "-dry-run",
	})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	out := ui.OutputWriter.String()
	must.StrNotContains(t, out, "\x1b")
	must.StrNotContains(t, out, "\nfake line")
	must.StrContains(t, out, `app/\x1b[2K\x1b[1Gok\x7cx\x0afake line`)
}

func TestOperatorMigrateExport_Writes(t *testing.T) {
	src := migratetest.NewSource(t)
	t.Setenv(EnvMigrateSourceToken, migratetest.Token)
	dir := t.TempDir()

	keyPath := filepath.Join(dir, "key.txt")
	ui := cli.NewMockUi()
	must.Eq(t, 0, (&OperatorMigrateKeygenCommand{Meta: Meta{Ui: ui}}).Run([]string{"-out=" + keyPath}))
	pub := ""
	for line := range strings.Lines(ui.OutputWriter.String()) {
		if p, ok := strings.CutPrefix(line, "Public key: "); ok {
			pub = strings.TrimSpace(p)
		}
	}
	must.StrHasPrefix(t, "age1pq1", pub)
	ids, err := migrate.ReadIdentityFile(keyPath)
	must.NoError(t, err)
	signPath, _, verifyText := signingKey(t)
	verify, err := migrate.ParseVerifyKey(verifyText)
	must.NoError(t, err)

	passFile := filepath.Join(dir, "pass")
	must.NoError(t, os.WriteFile(passFile, []byte("file passphrase\n"), 0o600))

	cases := []struct {
		name   string
		setup  func(t *testing.T)
		args   []string
		input  string
		ids    func(t *testing.T) []age.Identity
		signed bool
		fails  string
	}{
		{
			name:   "key pair",
			args:   []string{"-recipient=" + pub, "-sign-key=" + signPath},
			ids:    func(*testing.T) []age.Identity { return ids },
			signed: true,
		},
		{
			name:   "signed passphrase file",
			args:   []string{"-passphrase-file=" + passFile, "-sign-key=" + signPath},
			ids:    passphraseIDs("file passphrase"),
			signed: true,
		},
		{
			name: "passphrase file",
			args: []string{"-passphrase-file=" + passFile},
			ids:  passphraseIDs("file passphrase"),
		},
		{
			name:  "passphrase environment",
			setup: func(t *testing.T) { t.Setenv(EnvMigratePassphrase, "env passphrase") },
			ids:   passphraseIDs("env passphrase"),
		},
		{
			name:  "passphrase terminal",
			setup: func(t *testing.T) { t.Setenv(EnvMigratePassphrase, "") },
			input: "typed passphrase\ntyped passphrase\n",
			ids:   passphraseIDs("typed passphrase"),
		},
		{
			name:  "passphrases differ",
			setup: func(t *testing.T) { t.Setenv(EnvMigratePassphrase, "") },
			input: "typed passphrase\nother passphrase\n",
			fails: "do not match",
		},
		{
			name:  "empty passphrase",
			setup: func(t *testing.T) { t.Setenv(EnvMigratePassphrase, "") },
			input: "\n\n",
			fails: "passphrase is empty",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != nil {
				tc.setup(t)
			}
			out := filepath.Join(t.TempDir(), "cluster.age")
			ui := cli.NewMockUi()
			// MockUi reads each answer through a new bufio.Reader; one byte
			// at a time keeps the second answer for the second question.
			ui.InputReader = iotest.OneByteReader(strings.NewReader(tc.input))
			args := append([]string{"-source-address=" + src.URL, "-out=" + out}, tc.args...)
			code := (&OperatorMigrateExportCommand{Meta: Meta{Ui: ui}}).Run(args)

			all := ui.OutputWriter.String() + ui.ErrorWriter.String()
			must.StrNotContains(t, all, "passphrase\n")
			must.StrNotContains(t, all, "typed passphrase")
			must.StrNotContains(t, all, migratetest.VariableValue)
			must.StrNotContains(t, all, migratetest.Token)
			must.StrNotContains(t, all, migrate.SigningKeyPrefix)

			if tc.fails != "" {
				must.Eq(t, 1, code)
				must.StrContains(t, ui.ErrorWriter.String(), tc.fails)
				_, err := os.Stat(out)
				must.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
			must.StrContains(t, ui.OutputWriter.String(), "ncrypted export written to "+out)
			must.StrContains(t, ui.OutputWriter.String(), "Delete it once the push is done")

			info, err := os.Stat(out)
			must.NoError(t, err)
			must.Eq(t, os.FileMode(0o600), info.Mode().Perm())

			var v ed25519.PublicKey
			if tc.signed {
				v = verify
			}
			e, err := migrate.ReadFile(out, v, tc.ids(t)...)
			must.NoError(t, err)
			must.Eq(t, tc.signed, e.Signed)
			must.Eq(t, 2, e.Manifest.Counts.Jobs)
			must.Eq(t, src.URL, e.Manifest.SourceAddress)
		})
	}

	info, err := os.Stat(keyPath)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o600), info.Mode().Perm())
}

func passphraseIDs(p string) func(t *testing.T) []age.Identity {
	return func(t *testing.T) []age.Identity {
		id, err := migrate.PassphraseIdentity(p)
		must.NoError(t, err)
		return []age.Identity{id}
	}
}

func TestOperatorMigrateKeygen(t *testing.T) {
	ci.Parallel(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "key.txt")

	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no out", nil, 1, "-out option is required"},
		{"argument", []string{"-out=" + path, "extra"}, 1, "takes no arguments"},
		{"writes", []string{"-out=" + path}, 0, "Public key: age1pq1"},
		{"refuses existing", []string{"-out=" + path}, 1, "already exists"},
		{"signing without out", []string{"-signing"}, 1, "-out option is required"},
		{"writes signing key", []string{"-signing", "-out=" + filepath.Join(dir, "sign.txt")}, 0, "Verify key: wander-verify1"},
		{"refuses existing signing key", []string{"-signing", "-out=" + filepath.Join(dir, "sign.txt")}, 1, "already exists"},
		{"signing refuses an identity file", []string{"-signing", "-out=" + path}, 1, "already exists"},
	}
	for _, tc := range cases {
		ui := cli.NewMockUi()
		code := (&OperatorMigrateKeygenCommand{Meta: Meta{Ui: ui}}).Run(tc.args)
		must.Eq(t, tc.code, code, must.Sprint(tc.name))
		must.StrContains(t, ui.OutputWriter.String()+ui.ErrorWriter.String(), tc.want, must.Sprint(tc.name))
		must.StrNotContains(t, ui.OutputWriter.String()+ui.ErrorWriter.String(), "AGE-SECRET-KEY", must.Sprint(tc.name))
		must.StrNotContains(t, ui.OutputWriter.String()+ui.ErrorWriter.String(), migrate.SigningKeyPrefix, must.Sprint(tc.name))
	}

	// The printed verify key matches the key in the file, and the file is
	// private.
	signPath := filepath.Join(dir, "sign.txt")
	info, err := os.Stat(signPath)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o600), info.Mode().Perm())
	key, err := migrate.ReadSigningKeyFile(signPath)
	must.NoError(t, err)
	data, err := os.ReadFile(signPath)
	must.NoError(t, err)
	must.StrContains(t, string(data), "# verify key: "+migrate.FormatVerifyKey(key.Public().(ed25519.PublicKey)))
}
