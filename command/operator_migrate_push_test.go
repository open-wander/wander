// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/migrate"
	"github.com/open-wander/wander/helper/migrate/migratetest"
	"github.com/shoenig/test/must"
)

const pushPassphrase = "push test passphrase"

// writeExport encrypts the export to the push test passphrase.
func writeExport(t *testing.T, e *migrate.Export) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cluster.age")
	r, err := migrate.PassphraseRecipient(pushPassphrase)
	must.NoError(t, err)
	must.NoError(t, migrate.WriteFile(path, e, r))
	return path
}

func runPush(t *testing.T, input string, args ...string) (int, string, *cli.MockUi) {
	t.Helper()
	ui := cli.NewMockUi()
	ui.InputReader = strings.NewReader(input)
	code := (&OperatorMigratePushCommand{Meta: Meta{Ui: ui}}).Run(args)
	out := ui.OutputWriter.String() + ui.ErrorWriter.String()
	for _, s := range []string{
		migratetest.VariableValue, migratetest.TargetVariableValue,
		migratetest.SuppliedCSIValue, migratetest.CSISecretValue, pushPassphrase,
	} {
		must.StrNotContains(t, out, s)
	}
	return code, out, ui
}

func TestOperatorMigratePush_Help(t *testing.T) {
	ci.Parallel(t)
	var _ cli.Command = &OperatorMigratePushCommand{}
	cmds := Commands(&Meta{Ui: cli.NewMockUi()}, nil)
	_, ok := cmds["operator migrate push"]
	must.True(t, ok)

	cmd := &OperatorMigratePushCommand{}
	help := cmd.Help()
	must.StrContains(t, help, "Usage: wander operator migrate push")
	for _, flag := range []string{"-identity", "-passphrase-file", "-job", "-jobs", "-update-jobs", "-csi-secrets-file", "-dry-run"} {
		_, ok := cmd.AutocompleteFlags()[flag]
		must.True(t, ok, must.Sprintf("%s is completed", flag))
		must.RegexMatch(t, regexp.MustCompile(`\n  `+flag+`(=|\n)`), help, must.Sprintf("help documents %s", flag))
	}
	must.StrContains(t, help, EnvMigratePassphrase)
	must.StrContains(t, (&OperatorMigrateCommand{}).Help(), "migrate push -jobs all")
}

func TestOperatorMigratePush_FlagErrors(t *testing.T) {
	ci.Parallel(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no file", nil, "takes one argument"},
		{"two files", []string{"a", "b"}, "takes one argument"},
		{"jobs not all", []string{"-jobs=web", "f"}, `only accepts "all"`},
		{"job and jobs", []string{"-jobs=all", "-job=web", "f"}, "cannot be used together"},
		{"identity and passphrase file", []string{"-identity=k", "-passphrase-file=p", "f"}, "cannot be used together"},
		{"missing file", []string{filepath.Join(t.TempDir(), "none.age")}, "no such file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := runPush(t, "", tc.args...)
			must.Eq(t, 1, code)
			must.StrContains(t, out, tc.want)
		})
	}
}

// The tests below set environment variables, so they do not run in parallel.

func TestOperatorMigratePush_RefusesBeforeAnyRequest(t *testing.T) {
	t.Setenv(EnvMigratePassphrase, pushPassphrase)
	good := writeExport(t, migratetest.Export())

	changed := filepath.Join(t.TempDir(), "changed.age")
	data, err := os.ReadFile(good)
	must.NoError(t, err)
	data[len(data)-10] ^= 0x01
	must.NoError(t, os.WriteFile(changed, data, 0o600))

	keyFile := filepath.Join(t.TempDir(), "key.txt")
	pub, err := migrate.WriteIdentityFile(keyFile)
	must.NoError(t, err)
	toKey := filepath.Join(t.TempDir(), "key.age")
	must.NoError(t, migrate.WriteFile(toKey, migratetest.Export(), pub))
	otherKey := filepath.Join(t.TempDir(), "other.txt")
	_, err = migrate.WriteIdentityFile(otherKey)
	must.NoError(t, err)

	secrets := filepath.Join(t.TempDir(), "secrets.hcl")
	must.NoError(t, os.WriteFile(secrets, []byte(`"nfs-a" = { k = "v" }`), 0o600))

	cases := []struct {
		name string
		env  string
		args []string
		want string
	}{
		{name: "changed file", env: pushPassphrase, args: []string{changed}, want: "has been changed"},
		{name: "wrong passphrase", env: "wrong", args: []string{good}, want: "wrong passphrase or key"},
		{name: "key file without identity", env: pushPassphrase, args: []string{toKey}, want: "give its private key with -identity"},
		{name: "wrong identity", args: []string{"-identity=" + otherKey, toKey}, want: "wrong passphrase or key"},
		{name: "identity for passphrase file", args: []string{"-identity=" + keyFile, good}, want: "leave out -identity"},
		{name: "unknown job", env: pushPassphrase, args: []string{"-job=nope", good}, want: `no job "nope"`},
		{name: "bad secrets file", env: pushPassphrase, args: []string{"-csi-secrets-file=" + secrets, good}, want: "not namespace/volume-id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvMigratePassphrase, tc.env)
			tg := migratetest.NewTarget(t)
			code, out, _ := runPush(t, "", append([]string{"-address=" + tg.URL}, tc.args...)...)
			must.Eq(t, 1, code)
			must.StrContains(t, out, tc.want)
			must.SliceEmpty(t, tg.Requests())
		})
	}
}

func TestOperatorMigratePush_Pushes(t *testing.T) {
	t.Setenv(EnvMigratePassphrase, "")
	e := migratetest.Export()
	e.Manifest.SourceVersion = ""
	file := writeExport(t, e)
	passFile := filepath.Join(t.TempDir(), "pass")
	must.NoError(t, os.WriteFile(passFile, []byte(pushPassphrase+"\n"), 0o600))
	secrets := filepath.Join(t.TempDir(), "secrets.json")
	must.NoError(t, os.WriteFile(secrets,
		[]byte(`{"default/nfs-a": {"password": "`+migratetest.SuppliedCSIValue+`"}}`), 0o600))

	tg := migratetest.NewTarget(t)
	tg.Nodes = []string{migratetest.NodeID}
	tg.JobWarnings = "unknown field FutureJobField"

	// The first push, with the passphrase typed once, creates everything
	// but the jobs; the CSI volumes wait for their plugin.
	code, out, _ := runPush(t, pushPassphrase+"\n", "-address="+tg.URL, file)
	must.Eq(t, 0, code, must.Sprint(out))
	must.StrContains(t, out, "Source version = unknown")
	must.StrContains(t, out, "No job was registered. The export holds 4 jobs")
	must.StrContains(t, out, "CSI volumes are pending")
	must.StrContains(t, out, "ACL tokens to create on this cluster (none was created):")
	must.RegexMatch(t, regexp.MustCompile(`deployer\s+client\s+readonly\s+ops\s+true\s+2027-01-01T00:00:00Z`), out)
	must.RegexMatch(t, regexp.MustCompile(`admin\s+management\s+<none>\s+<none>\s+false\s+never`), out)
	for _, w := range tg.Writes() {
		must.NotEq(t, "/v1/jobs", w.Path)
		must.StrNotContains(t, w.Path, "/v1/acl/token")
	}

	// The plugin job, then the volumes on a rerun.
	code, out, _ = runPush(t, "", "-address="+tg.URL, "-passphrase-file="+passFile, "-job=team/nfs-node", file)
	must.Eq(t, 0, code, must.Sprint(out))
	must.RegexMatch(t, regexp.MustCompile(`job\s+team\s+nfs-node\s+created\s+from the JSON job`), out)
	must.StrContains(t, out, "Warnings for job team/nfs-node:\nunknown field FutureJobField")

	tg.SetPlugin("nfs", migratetest.Plugin{NodesHealthy: 1})
	t.Setenv(EnvMigratePassphrase, pushPassphrase)
	code, out, _ = runPush(t, "", "-address="+tg.URL, "-csi-secrets-file="+secrets, file)
	must.Eq(t, 0, code, must.Sprint(out))
	must.RegexMatch(t, regexp.MustCompile(`csi volume\s+default\s+nfs-a\s+created`), out)
	must.RegexMatch(t, regexp.MustCompile(`variable\s+default\s+app/db\s+present`), out)
	_, ok := tg.Object("csi volume/default/nfs-a")
	must.True(t, ok)

	// A dry run of every job sends no write.
	writes := len(tg.Writes())
	code, out, _ = runPush(t, "", "-address="+tg.URL, "-dry-run", "-jobs=all", file)
	must.Eq(t, 0, code, must.Sprint(out))
	must.RegexMatch(t, regexp.MustCompile(`job\s+default\s+web\s+would create\s+from the job file`), out)
	must.StrContains(t, out, "Dry run: nothing was created.")
	must.Eq(t, writes, len(tg.Writes()))
}

func TestOperatorMigratePush_KeyPair(t *testing.T) {
	t.Setenv(EnvMigratePassphrase, "")
	keyFile := filepath.Join(t.TempDir(), "key.txt")
	pub, err := migrate.WriteIdentityFile(keyFile)
	must.NoError(t, err)
	file := filepath.Join(t.TempDir(), "cluster.age")
	must.NoError(t, migrate.WriteFile(file, migratetest.Export(), age.Recipient(pub)))

	tg := migratetest.NewTarget(t)
	tg.ACLDisabled = true
	code, out, _ := runPush(t, "", "-address="+tg.URL, "-identity="+keyFile, "-job=web", file)
	must.Eq(t, 0, code, must.Sprint(out))
	must.RegexMatch(t, regexp.MustCompile(`acl policy\s+<none>\s+readonly\s+not created\s+ACLs are disabled on the target`), out)
	must.RegexMatch(t, regexp.MustCompile(`job\s+default\s+web\s+created\s+from the job file`), out)
	must.StrNotContains(t, out, "AGE-SECRET-KEY")
}

func TestOperatorMigratePush_FailureExitCode(t *testing.T) {
	t.Setenv(EnvMigratePassphrase, pushPassphrase)
	e := migratetest.Export()
	e.Jobs = append(e.Jobs, migrate.Job{Namespace: "default", ID: "noid", JSON: []byte(`{"Name":"noid"}`)})
	file := writeExport(t, e)
	tg := migratetest.NewTarget(t)
	code, out, _ := runPush(t, "", "-address="+tg.URL, "-job=noid", file)
	must.Eq(t, 1, code)
	must.RegexMatch(t, regexp.MustCompile(`job\s+default\s+noid\s+failed`), out)
	must.StrContains(t, out, "The cluster refused some objects")
}
