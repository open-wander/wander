// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/shoenig/test/must"
)

// e2eVariableValue is the value seeded on the source. It must reach the
// target unchanged and never appear in anything a command prints.
const e2eVariableValue = "e2e-variable-value-3f9c1a"

// e2eJobSource is submitted to the source with a -var, so that the push has
// to parse it with the variables it was submitted with. The job uses the
// seeded namespace and node pool, so registering it also checks that push
// created them first.
const e2eJobSource = `
variable "image" {
  type = string
}

job "web" {
  namespace = "team"
  node_pool = "edge"

  group "web" {
    task "web" {
      driver = "docker"
      config {
        image = var.image
      }
    }
  }
}
`

// runMigrateCommand runs one migrate command and returns its exit code and
// everything it printed. It fails the test if the variable value was printed.
func runMigrateCommand(t *testing.T, cmd func(cli.Ui) cli.Command, args ...string) (int, string) {
	t.Helper()
	ui := cli.NewMockUi()
	code := cmd(ui).Run(args)
	out := ui.OutputWriter.String() + ui.ErrorWriter.String()
	must.StrNotContains(t, out, e2eVariableValue)
	return code, out
}

func migrateKeygen(ui cli.Ui) cli.Command { return &OperatorMigrateKeygenCommand{Meta: Meta{Ui: ui}} }
func migrateExport(ui cli.Ui) cli.Command { return &OperatorMigrateExportCommand{Meta: Meta{Ui: ui}} }
func migratePush(ui cli.Ui) cli.Command   { return &OperatorMigratePushCommand{Meta: Meta{Ui: ui}} }
func jobRun(ui cli.Ui) cli.Command        { return &JobRunCommand{Meta: Meta{Ui: ui}} }

// TestOperatorMigrate_EndToEnd moves a seeded cluster to an empty one with
// keygen, export and push against two real agents, and checks each push
// against the state of the target rather than against the report alone.
func TestOperatorMigrate_EndToEnd(t *testing.T) {
	// The source token variable would otherwise reach the export.
	t.Setenv(EnvMigrateSourceToken, "")
	t.Setenv(EnvMigratePassphrase, "")

	_, src, srcURL := testServer(t, false, nil)
	_, dst, dstURL := testServer(t, false, nil)

	seedMigrationSource(t, src, srcURL)

	dir := t.TempDir()
	keyFile := filepath.Join(dir, "migrate-key.txt")
	signFile := filepath.Join(dir, "migrate-sign.txt")
	exportFile := filepath.Join(dir, "cluster.age")

	code, out := runMigrateCommand(t, migrateKeygen, "-out="+keyFile)
	must.Eq(t, 0, code, must.Sprint(out))
	pub := regexp.MustCompile(`Public key: (age1pq1\S+)`).FindStringSubmatch(out)
	must.SliceLen(t, 2, pub, must.Sprint(out))

	code, out = runMigrateCommand(t, migrateKeygen, "-signing", "-out="+signFile)
	must.Eq(t, 0, code, must.Sprint(out))
	verify := regexp.MustCompile(`Verify key: (wander-verify1\S+)`).FindStringSubmatch(out)
	must.SliceLen(t, 2, verify, must.Sprint(out))

	code, out = runMigrateCommand(t, migrateExport,
		"-source-address="+srcURL, "-recipient="+pub[1], "-sign-key="+signFile, "-out="+exportFile)
	must.Eq(t, 0, code, must.Sprint(out))
	must.StrContains(t, out, "Signed and encrypted export written to")
	must.RegexMatch(t, regexp.MustCompile(`Variables\s+= 1`), out)
	must.RegexMatch(t, regexp.MustCompile(`Jobs\s+= 1`), out)
	data, err := os.ReadFile(filepath.Clean(exportFile))
	must.NoError(t, err)
	must.StrNotContains(t, string(data), e2eVariableValue)

	push := func(t *testing.T, args ...string) string {
		t.Helper()
		args = append([]string{"-address=" + dstURL, "-identity=" + keyFile, "-verify-key=" + verify[1]}, args...)
		code, out := runMigrateCommand(t, migratePush, append(args, exportFile)...)
		must.Eq(t, 0, code, must.Sprint(out))
		must.RegexMatch(t, regexp.MustCompile(`Signature\s+= verified`), out)
		return out
	}

	t.Run("push without the verify key sends nothing", func(t *testing.T) {
		code, out := runMigrateCommand(t, migratePush, "-address="+dstURL, "-identity="+keyFile, exportFile)
		must.Eq(t, 1, code)
		must.StrContains(t, out, "-verify-key")
		assertTargetState(t, dst, false, false)
	})

	t.Run("dry run creates nothing", func(t *testing.T) {
		out := push(t, "-dry-run", "-job=team/web")
		for _, re := range []string{
			`namespace\s+<none>\s+team\s+would create`,
			`node pool\s+<none>\s+edge\s+would create`,
			`variable\s+team\s+app/config\s+would create`,
			`job\s+team\s+web\s+would create\s+from the job file`,
		} {
			must.RegexMatch(t, regexp.MustCompile(re), out)
		}
		must.StrContains(t, out, "Dry run: nothing was created.")
		assertTargetState(t, dst, false, false)
	})

	t.Run("first push creates all but the job", func(t *testing.T) {
		out := push(t)
		for _, re := range []string{
			`namespace\s+<none>\s+team\s+created`,
			`node pool\s+<none>\s+edge\s+created`,
			`variable\s+team\s+app/config\s+created`,
		} {
			must.RegexMatch(t, regexp.MustCompile(re), out)
		}
		must.StrContains(t, out, "No job was registered. The export holds 1 jobs")
		assertTargetState(t, dst, true, false)
	})

	t.Run("second push changes nothing", func(t *testing.T) {
		before, _, err := dst.Variables().Read("app/config", &api.QueryOptions{Namespace: "team"})
		must.NoError(t, err)

		out := push(t)
		for _, re := range []string{
			`namespace\s+<none>\s+team\s+present`,
			`node pool\s+<none>\s+edge\s+present`,
			`variable\s+team\s+app/config\s+present\s+not overwritten; same keys`,
		} {
			must.RegexMatch(t, regexp.MustCompile(re), out)
		}
		must.RegexMatch(t, regexp.MustCompile(`Summary: [^\n]*present`), out)
		must.StrNotContains(t, out, " created")
		assertTargetState(t, dst, true, false)

		after, _, err := dst.Variables().Read("app/config", &api.QueryOptions{Namespace: "team"})
		must.NoError(t, err)
		must.Eq(t, before.ModifyIndex, after.ModifyIndex)
	})

	t.Run("push with a job registers it from its source", func(t *testing.T) {
		out := push(t, "-job=team/web")
		must.RegexMatch(t, regexp.MustCompile(`job\s+team\s+web\s+created\s+from the job file`), out)
		assertTargetState(t, dst, true, true)

		job, _, err := dst.Jobs().Info("web", &api.QueryOptions{Namespace: "team"})
		must.NoError(t, err)
		must.Eq(t, "edge", *job.NodePool)
		must.Eq(t, "busybox:1", job.TaskGroups[0].Tasks[0].Config["image"])

		sub, _, err := dst.Jobs().Submission("web", int(*job.Version), &api.QueryOptions{Namespace: "team"})
		must.NoError(t, err)
		must.Eq(t, e2eJobSource, sub.Source)
		must.Eq(t, "hcl2", sub.Format)
		must.Eq(t, map[string]string{"image": "busybox:1"}, sub.VariableFlags)
	})
}

// seedMigrationSource creates a namespace, a node pool, a variable and a job
// submitted from HCL source on the source agent, all through its HTTP API.
func seedMigrationSource(t *testing.T, c *api.Client, addr string) {
	t.Helper()
	_, err := c.Namespaces().Register(&api.Namespace{Name: "team", Description: "migrated"}, nil)
	must.NoError(t, err)
	_, err = c.NodePools().Register(&api.NodePool{Name: "edge", Description: "migrated"}, nil)
	must.NoError(t, err)
	_, _, err = c.Variables().Create(&api.Variable{
		Namespace: "team",
		Path:      "app/config",
		Items:     api.VariableItems{"password": e2eVariableValue},
	}, &api.WriteOptions{Namespace: "team"})
	must.NoError(t, err)

	jobFile := filepath.Join(t.TempDir(), "web.nomad.hcl")
	must.NoError(t, os.WriteFile(jobFile, []byte(e2eJobSource), 0o600))
	code, out := runMigrateCommand(t, jobRun, "-address="+addr, "-detach", "-var=image=busybox:1", jobFile)
	must.Eq(t, 0, code, must.Sprint(out))
}

// assertTargetState checks the target for the seeded objects. The variable,
// where present, must hold the value from the source.
func assertTargetState(t *testing.T, c *api.Client, infra, job bool) {
	t.Helper()
	namespaces, _, err := c.Namespaces().List(nil)
	must.NoError(t, err)
	must.Eq(t, infra, hasName(namespaces, func(n *api.Namespace) string { return n.Name }, "team"))

	pools, _, err := c.NodePools().List(nil)
	must.NoError(t, err)
	must.Eq(t, infra, hasName(pools, func(p *api.NodePool) string { return p.Name }, "edge"))

	vars, _, err := c.Variables().List(&api.QueryOptions{Namespace: "*"})
	must.NoError(t, err)
	must.Eq(t, infra, hasName(vars, func(v *api.VariableMetadata) string { return v.Namespace + "/" + v.Path }, "team/app/config"))
	if infra {
		v, _, err := c.Variables().Read("app/config", &api.QueryOptions{Namespace: "team"})
		must.NoError(t, err)
		must.True(t, v.Items["password"] == e2eVariableValue, must.Sprint("the variable value differs from the source"))
	}

	jobs, _, err := c.Jobs().List(&api.QueryOptions{Namespace: "*"})
	must.NoError(t, err)
	must.Eq(t, job, hasName(jobs, func(j *api.JobListStub) string { return j.Namespace + "/" + j.ID }, "team/web"))
}

func hasName[T any](items []T, name func(T) string, want string) bool {
	return slices.ContainsFunc(items, func(it T) bool { return name(it) == want })
}
