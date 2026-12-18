// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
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
	must.StrContains(t, (&OperatorMigrateKeygenCommand{}).Help(), "  -out=<file>")
}

func TestOperatorMigrateExport_FlagErrors(t *testing.T) {
	ci.Parallel(t)
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.age")
	must.NoError(t, os.WriteFile(existing, nil, 0o600))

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
		{"existing out", []string{"-source-address=http://x", "-out=" + existing, "-recipient=age1x"}, "already exists"},
		{"missing directory", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "no", "c.age"),
			"-recipient=age1x"}, "does not exist"},
		{"bad recipient", []string{"-source-address=http://x", "-out=" + filepath.Join(dir, "d.age"),
			"-recipient=age1x"}, "invalid recipient"},
		{"unknown flag", []string{"-address=http://x"}, "flag provided but not defined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ui := cli.NewMockUi()
			code := (&OperatorMigrateExportCommand{Meta: Meta{Ui: ui}}).Run(tc.args)
			must.Eq(t, 1, code)
			must.StrContains(t, ui.ErrorWriter.String(), tc.want)
			must.StrNotContains(t, ui.ErrorWriter.String(), "pw@")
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

	ui := cli.NewMockUi()
	code := (&OperatorMigrateExportCommand{Meta: Meta{Ui: ui}}).Run([]string{
		"-source-address=" + src.URL, "-source-token=" + migratetest.Token, "-dry-run",
	})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	out := ui.OutputWriter.String()
	must.StrContains(t, out, "Unreadable objects:")
	must.StrContains(t, out, "team")
	must.StrContains(t, out, "app/db")
	must.StrContains(t, out, "permission denied (HTTP 403)")
	must.StrNotContains(t, out, migratetest.VariableValue)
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

	passFile := filepath.Join(dir, "pass")
	must.NoError(t, os.WriteFile(passFile, []byte("file passphrase\n"), 0o600))

	cases := []struct {
		name  string
		setup func(t *testing.T)
		args  []string
		input string
		ids   func(t *testing.T) []age.Identity
		fails string
	}{
		{
			name: "key pair",
			args: []string{"-recipient=" + pub},
			ids:  func(*testing.T) []age.Identity { return ids },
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

			if tc.fails != "" {
				must.Eq(t, 1, code)
				must.StrContains(t, ui.ErrorWriter.String(), tc.fails)
				_, err := os.Stat(out)
				must.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
			must.StrContains(t, ui.OutputWriter.String(), "Encrypted export written to "+out)

			info, err := os.Stat(out)
			must.NoError(t, err)
			must.Eq(t, os.FileMode(0o600), info.Mode().Perm())

			e, err := migrate.ReadFile(out, tc.ids(t)...)
			must.NoError(t, err)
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
	}
	for _, tc := range cases {
		ui := cli.NewMockUi()
		code := (&OperatorMigrateKeygenCommand{Meta: Meta{Ui: ui}}).Run(tc.args)
		must.Eq(t, tc.code, code, must.Sprint(tc.name))
		must.StrContains(t, ui.OutputWriter.String()+ui.ErrorWriter.String(), tc.want, must.Sprint(tc.name))
		must.StrNotContains(t, ui.OutputWriter.String()+ui.ErrorWriter.String(), "AGE-SECRET-KEY", must.Sprint(tc.name))
	}
}
