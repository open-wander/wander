// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/helper/migrate"
	"github.com/open-wander/wander/helper/migrate/migratetest"
	"github.com/shoenig/test/must"
)

func newPusher(t *testing.T, tg *migratetest.Target) *migrate.Pusher {
	t.Helper()
	client, err := api.NewClient(&api.Config{Address: tg.URL})
	must.NoError(t, err)
	return &migrate.Pusher{Client: client}
}

func push(t *testing.T, p *migrate.Pusher, e *migrate.Export) *migrate.Report {
	t.Helper()
	rep, err := p.Push(context.Background(), e)
	must.NoError(t, err)
	assertNoSecrets(t, fmt.Sprintf("%+v", rep))
	return rep
}

func assertNoSecrets(t *testing.T, out string) {
	t.Helper()
	for _, s := range []string{
		migratetest.VariableValue, migratetest.TargetVariableValue,
		migratetest.SuppliedCSIValue, migratetest.CSISecretValue,
	} {
		must.StrNotContains(t, out, s)
	}
}

// statuses maps "kind namespace/name" to the status, for compact asserts.
func statuses(rep *migrate.Report) map[string]migrate.Status {
	out := map[string]migrate.Status{}
	for _, r := range rep.Results {
		out[resultKey(r)] = r.Status
	}
	return out
}

func resultKey(r migrate.Result) string {
	if r.Namespace == "" {
		return r.Kind + " " + r.Name
	}
	return r.Kind + " " + r.Namespace + "/" + r.Name
}

func result(t *testing.T, rep *migrate.Report, key string) migrate.Result {
	t.Helper()
	i := slices.IndexFunc(rep.Results, func(r migrate.Result) bool { return resultKey(r) == key })
	must.NonNegative(t, i, must.Sprintf("no result for %s in %+v", key, rep.Results))
	return rep.Results[i]
}

// readyTarget has the node of the first host volume and a healthy plugin.
func readyTarget(t *testing.T) *migratetest.Target {
	tg := migratetest.NewTarget(t)
	tg.Nodes = []string{migratetest.NodeID}
	tg.SetPlugin("nfs", migratetest.Plugin{NodesHealthy: 2})
	return tg
}

func secrets() map[string]map[string]string {
	return map[string]map[string]string{"default/nfs-a": {"password": migratetest.SuppliedCSIValue}}
}

// writeKind names the object type of a write request, to check the order.
func writeKind(r migratetest.Request) string {
	switch {
	case r.Path == "/v1/node/pools":
		return "node pool"
	case r.Path == "/v1/namespace":
		return "namespace"
	case strings.HasPrefix(r.Path, "/v1/acl/policy/"):
		return "acl policy"
	case r.Path == "/v1/acl/role":
		return "acl role"
	case strings.HasPrefix(r.Path, "/v1/var/"):
		return "variable"
	case r.Path == "/v1/volume/host/register":
		return "host volume"
	case strings.HasPrefix(r.Path, "/v1/volume/csi/"):
		return "csi volume"
	case r.Path == "/v1/jobs":
		return "job"
	}
	return "unexpected " + r.Method + " " + r.Path
}

func TestPush_CreatesInOrder(t *testing.T) {
	tg := readyTarget(t)
	p := newPusher(t, tg)
	p.CSISecrets = secrets()
	e := migratetest.Export()
	p.Jobs, _ = migrate.SelectJobs(e, nil, true)

	rep := push(t, p, e)
	must.False(t, rep.Failed(), must.Sprintf("%+v", rep.Results))

	var kinds []string
	for _, w := range tg.Writes() {
		kinds = append(kinds, writeKind(w))
	}
	must.Eq(t, []string{
		"node pool", "namespace", "acl policy", "acl role",
		"variable", "variable", "host volume", "csi volume", "csi volume",
		"job", "job", "job", "job",
	}, kinds)

	must.Eq(t, map[string]migrate.Status{
		"node pool all":            migrate.StatusPresent,
		"node pool default":        migrate.StatusPresent,
		"node pool gpu":            migrate.StatusCreated,
		"namespace default":        migrate.StatusPresent,
		"namespace team":           migrate.StatusCreated,
		"acl policy readonly":      migrate.StatusCreated,
		"acl role ops":             migrate.StatusCreated,
		"variable default/app/db":  migrate.StatusCreated,
		"variable team/team/cfg":   migrate.StatusCreated,
		"host volume default/data": migrate.StatusCreated,
		"host volume default/logs": migrate.StatusNotCreated,
		"csi volume default/nfs-a": migrate.StatusCreated,
		"csi volume team/nfs-b":    migrate.StatusCreated,
		"job default/web":          migrate.StatusCreated,
		"job default/batch":        migrate.StatusCreated,
		"job default/broken":       migrate.StatusCreated,
		"job team/nfs-node":        migrate.StatusCreated,
	}, statuses(rep))
	must.StrContains(t, result(t, rep, "host volume default/logs").Detail, "is not in this cluster")

	// The role gets a new ID from the target; the source ID is never sent.
	role, ok := tg.Object("acl role/ops")
	must.True(t, ok)
	must.StrNotContains(t, string(role), "source-role-id")
	must.StrContains(t, string(role), `"Name":"readonly"`)

	// A new variable is created with a check-and-set index of 0.
	for _, w := range tg.Writes() {
		if writeKind(w) == "variable" {
			must.StrContains(t, w.Query, "cas=0")
		}
	}
}

func TestPush_RerunReportsPresent(t *testing.T) {
	tg := readyTarget(t)
	e := migratetest.Export()
	jobs, _ := migrate.SelectJobs(e, nil, true)

	first := newPusher(t, tg)
	first.CSISecrets, first.Jobs = secrets(), jobs
	push(t, first, e)
	writes := len(tg.Writes())

	second := newPusher(t, tg)
	second.CSISecrets, second.Jobs = secrets(), jobs
	rep := push(t, second, e)
	must.Eq(t, writes, len(tg.Writes()), must.Sprint("a rerun writes nothing"))
	for _, r := range rep.Results {
		if r.Kind == migrate.KindHostVolume && r.Name == "logs" {
			must.Eq(t, migrate.StatusNotCreated, r.Status)
			continue
		}
		must.Eq(t, migrate.StatusPresent, r.Status, must.Sprint(resultKey(r)))
	}
}

func TestPush_DryRunCreatesNothing(t *testing.T) {
	tg := readyTarget(t)
	p := newPusher(t, tg)
	p.DryRun = true
	e := migratetest.Export()
	p.Jobs, _ = migrate.SelectJobs(e, nil, true)

	rep := push(t, p, e)
	must.SliceEmpty(t, tg.Writes())
	for _, r := range tg.Requests() {
		must.Eq(t, http.MethodGet, r.Method)
	}
	st := statuses(rep)
	must.Eq(t, migrate.StatusWouldCreate, st["namespace team"])
	must.Eq(t, migrate.StatusWouldCreate, st["acl role ops"])
	must.Eq(t, migrate.StatusWouldCreate, st["variable team/team/cfg"])
	must.Eq(t, migrate.StatusWouldCreate, st["job default/web"])
	must.Eq(t, migrate.StatusWouldCreate, st["csi volume team/nfs-b"])
	// The reasons an object cannot be created are listed in a dry run too.
	must.Eq(t, migrate.StatusNotCreated, st["csi volume default/nfs-a"])
	must.Eq(t, migrate.StatusNotCreated, st["host volume default/logs"])
	must.StrContains(t, result(t, rep, "job default/batch").Detail, "from the JSON job")
	must.Eq(t, "from the job file", result(t, rep, "job default/web").Detail)

	// Nothing in a namespace that would be created is looked up there.
	for _, r := range tg.Requests() {
		must.StrNotContains(t, r.Query, "namespace=team")
	}
}

func TestPush_JobSelection(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		all   bool
		jobs  []string
		fails string
	}{
		{name: "none", jobs: nil},
		{name: "one", args: []string{"web"}, jobs: []string{"default/web"}},
		{name: "qualified", args: []string{"team/nfs-node"}, jobs: []string{"team/nfs-node"}},
		{name: "repeated", args: []string{"web", "batch", "default/web"}, jobs: []string{"default/web", "default/batch"}},
		{name: "all", all: true, jobs: []string{"default/web", "default/batch", "default/broken", "team/nfs-node"}},
		{name: "unknown", args: []string{"nope"}, fails: `no job "nope"`},
		{name: "wrong namespace", args: []string{"team/web"}, fails: `no job "team/web"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := migratetest.Export()
			refs, err := migrate.SelectJobs(e, tc.args, tc.all)
			if tc.fails != "" {
				must.ErrorContains(t, err, tc.fails)
				return
			}
			must.NoError(t, err)

			tg := readyTarget(t)
			p := newPusher(t, tg)
			p.Jobs = refs
			push(t, p, e)
			var registered []string
			for _, w := range tg.Writes() {
				if w.Path == "/v1/jobs" {
					var req struct {
						Job struct{ ID, Namespace string }
					}
					must.NoError(t, json.Unmarshal([]byte(w.Body), &req))
					registered = append(registered, req.Job.Namespace+"/"+req.Job.ID)
				}
			}
			must.Eq(t, tc.jobs, registered)
		})
	}
}

func TestSelectJobs_Ambiguous(t *testing.T) {
	e := migratetest.Export()
	e.Jobs = append(e.Jobs, migrate.Job{Namespace: "team", ID: "web", JSON: json.RawMessage(`{"ID":"web"}`)})
	_, err := migrate.SelectJobs(e, []string{"web"}, false)
	must.ErrorContains(t, err, "more than one namespace")
	refs, err := migrate.SelectJobs(e, []string{"team/web"}, false)
	must.NoError(t, err)
	must.Eq(t, []migrate.JobRef{{Namespace: "team", ID: "web"}}, refs)
}

func TestPush_JobSubmissionAndJSONFallback(t *testing.T) {
	tg := readyTarget(t)
	tg.JobWarnings = "1 warning: unknown field FutureJobField"
	p := newPusher(t, tg)
	e := migratetest.Export()
	p.Jobs, _ = migrate.SelectJobs(e, []string{"web", "batch", "broken"}, false)
	rep := push(t, p, e)

	// The job file is parsed with its variables and sent with the
	// submission, so that the target keeps the source.
	raw, ok := tg.Object("job/default/web")
	must.True(t, ok)
	var web struct {
		Job        api.Job
		Submission api.JobSubmission
	}
	must.NoError(t, json.Unmarshal(raw, &web))
	must.Eq(t, "default", *web.Job.Namespace)
	must.Eq(t, 2, *web.Job.TaskGroups[0].Count)
	must.Eq(t, migratetest.JobVariableValue, web.Job.TaskGroups[0].Tasks[0].Config["image"])
	must.Eq(t, "hcl2", web.Submission.Format)
	must.Eq(t, migratetest.WebJobSource, web.Submission.Source)
	must.Eq(t, map[string]string{"image": migratetest.JobVariableValue}, web.Submission.VariableFlags)
	must.Eq(t, "count = 2\n", web.Submission.Variables)
	must.Eq(t, "from the job file", result(t, rep, "job default/web").Detail)

	// Without a job file, the JSON job is sent as exported, unknown fields
	// included, and without a submission.
	raw, ok = tg.Object("job/default/batch")
	must.True(t, ok)
	must.StrContains(t, string(raw), `"FutureJobField":{"x":1}`)
	must.StrNotContains(t, string(raw), "Submission")
	batch := result(t, rep, "job default/batch")
	must.Eq(t, "from the JSON job: the source kept no job file", batch.Detail)
	must.Eq(t, tg.JobWarnings, batch.Warnings)

	broken := result(t, rep, "job default/broken")
	must.Eq(t, migrate.StatusCreated, broken.Status)
	must.StrContains(t, broken.Detail, "from the JSON job: the job file does not parse")
}

func TestParseSubmission_RedactsVariables(t *testing.T) {
	sub, _ := json.Marshal(map[string]any{
		"Source":        `variable "n" { type = number }` + "\njob \"x\" { group \"g\" { count = var.n } }",
		"Format":        "hcl2",
		"VariableFlags": map[string]string{"n": "not-a-number-secret"},
	})
	job, _, why := migrate.ParseSubmission(&migrate.Job{ID: "x", Submission: sub})
	must.Nil(t, job)
	must.StrContains(t, why, "does not parse")
	must.StrNotContains(t, why, "not-a-number-secret")

	other, _ := json.Marshal(map[string]any{"Source": "job x {}", "Format": "hcl1"})
	_, _, why = migrate.ParseSubmission(&migrate.Job{ID: "x", Submission: other})
	must.Eq(t, "the job file is hcl1, which push does not parse", why)
}

func TestPush_UpdateJobs(t *testing.T) {
	tg := readyTarget(t)
	tg.Put("job/default/web", `{"ID":"web"}`)
	e := migratetest.Export()
	refs, _ := migrate.SelectJobs(e, []string{"web"}, false)

	p := newPusher(t, tg)
	p.Jobs = refs
	rep := push(t, p, e)
	must.Eq(t, migrate.StatusPresent, result(t, rep, "job default/web").Status)
	must.SliceEmpty(t, slices.DeleteFunc(tg.Writes(), func(r migratetest.Request) bool { return r.Path != "/v1/jobs" }))

	p.UpdateJobs = true
	p.DryRun = true
	rep = push(t, p, e)
	must.Eq(t, migrate.StatusWouldUpdate, result(t, rep, "job default/web").Status)

	p.DryRun = false
	rep = push(t, p, e)
	must.Eq(t, migrate.StatusUpdated, result(t, rep, "job default/web").Status)
	raw, _ := tg.Object("job/default/web")
	must.StrContains(t, string(raw), "Submission")
}

func TestPush_ExistingVariableNotOverwritten(t *testing.T) {
	tg := readyTarget(t)
	existing := `{"Namespace":"default","Path":"app/db","Items":{"password":"` + migratetest.TargetVariableValue +
		`","host":"` + migratetest.TargetVariableValue + `"}}`
	tg.Put("variable/default/app/db", existing)

	rep := push(t, newPusher(t, tg), migratetest.Export())
	r := result(t, rep, "variable default/app/db")
	must.Eq(t, migrate.StatusPresent, r.Status)
	must.Eq(t, "not overwritten; keys differ; only in the export: user; only on the target: host", r.Detail)
	got, _ := tg.Object("variable/default/app/db")
	must.Eq(t, existing, string(got))
	for _, w := range tg.Writes() {
		must.NotEq(t, "/v1/var/app/db", w.Path)
	}
}

// A variable created between the read and the write is refused by the
// check-and-set index, and the conflict answer, which holds the stored
// values, is not printed.
func TestPush_VariableRaceNotOverwritten(t *testing.T) {
	tg := readyTarget(t)
	e := migratetest.Export()
	e.Variables = e.Variables[:1]
	stored := `{"Namespace":"default","Path":"app/db","Items":{"password":"` + migratetest.TargetVariableValue + `"}}`

	// The fake stores the variable as soon as the read has been answered.
	tg.CreateOnMiss("variable/default/app/db", stored)
	p := newPusher(t, tg)

	rep := push(t, p, e)
	r := result(t, rep, "variable default/app/db")
	must.Eq(t, migrate.StatusPresent, r.Status)
	must.StrContains(t, r.Detail, "created on the target while push ran")
	got, _ := tg.Object("variable/default/app/db")
	must.Eq(t, stored, string(got))
}

func TestPush_CSIVolumes(t *testing.T) {
	e := migratetest.Export()
	e.Jobs = nil

	tg := migratetest.NewTarget(t)
	p := newPusher(t, tg)
	p.CSISecrets = secrets()

	// Without the plugin, both volumes wait for it.
	rep := push(t, p, e)
	for _, key := range []string{"csi volume default/nfs-a", "csi volume team/nfs-b"} {
		r := result(t, rep, key)
		must.Eq(t, migrate.StatusPending, r.Status)
		must.StrContains(t, r.Detail, "push the plugin jobs, then run push again")
	}

	// A plugin that needs a controller is not healthy without one.
	tg.SetPlugin("nfs", migratetest.Plugin{ControllerRequired: true, NodesHealthy: 1})
	rep = push(t, p, e)
	must.StrContains(t, result(t, rep, "csi volume team/nfs-b").Detail, "has no healthy controller")

	// Once healthy, a volume that needs secrets is refused without them.
	tg.SetPlugin("nfs", migratetest.Plugin{ControllerRequired: true, ControllersHealthy: 1, NodesHealthy: 1})
	p.CSISecrets = nil
	rep = push(t, p, e)
	r := result(t, rep, "csi volume default/nfs-a")
	must.Eq(t, migrate.StatusNotCreated, r.Status)
	must.StrContains(t, r.Detail, "-csi-secrets-file")
	must.Eq(t, migrate.StatusCreated, result(t, rep, "csi volume team/nfs-b").Status)
	_, ok := tg.Object("csi volume/default/nfs-a")
	must.False(t, ok)

	// With the secrets, it is registered with them.
	p.CSISecrets = secrets()
	rep = push(t, p, e)
	must.Eq(t, migrate.StatusCreated, result(t, rep, "csi volume default/nfs-a").Status)
	must.Eq(t, migrate.StatusPresent, result(t, rep, "csi volume team/nfs-b").Status)
	raw, ok := tg.Object("csi volume/default/nfs-a")
	must.True(t, ok)
	var vol api.CSIVolume
	must.NoError(t, json.Unmarshal(raw, &vol))
	must.Eq(t, api.CSISecrets{"password": migratetest.SuppliedCSIValue}, vol.Secrets)
	must.Eq(t, "nfs", vol.PluginID)
	must.Eq(t, "default", vol.Namespace)
}

func TestPush_ACLsDisabled(t *testing.T) {
	tg := readyTarget(t)
	tg.ACLDisabled = true
	rep := push(t, newPusher(t, tg), migratetest.Export())
	for _, key := range []string{"acl policy readonly", "acl role ops"} {
		r := result(t, rep, key)
		must.Eq(t, migrate.StatusNotCreated, r.Status)
		must.Eq(t, "ACLs are disabled on the target", r.Detail)
	}
	for _, w := range tg.Writes() {
		must.False(t, strings.HasPrefix(w.Path, "/v1/acl/"))
	}
	must.False(t, rep.Failed())
}

func TestPush_RoleWithUnknownPolicy(t *testing.T) {
	tg := readyTarget(t)
	e := migratetest.Export()
	e.ACLRoles = append(e.ACLRoles, json.RawMessage(`{"ID":"r2","Name":"ghostly","Policies":[{"Name":"ghost"}]}`))
	rep := push(t, newPusher(t, tg), e)
	r := result(t, rep, "acl role ghostly")
	must.Eq(t, migrate.StatusNotCreated, r.Status)
	must.Eq(t, "linked policies are not on the target: ghost", r.Detail)
	must.Eq(t, migrate.StatusCreated, result(t, rep, "acl role ops").Status)
}

func TestPush_RefusedObjectIsReportedAndPushGoesOn(t *testing.T) {
	tg := readyTarget(t)
	e := migratetest.Export()
	// The fake refuses a job without an ID, as Wander does.
	e.Jobs = append(e.Jobs, migrate.Job{Namespace: "default", ID: "noid", JSON: json.RawMessage(`{"Name":"noid"}`)})
	p := newPusher(t, tg)
	p.Jobs, _ = migrate.SelectJobs(e, []string{"noid", "batch"}, false)
	rep := push(t, p, e)
	must.True(t, rep.Failed())
	r := result(t, rep, "job default/noid")
	must.Eq(t, migrate.StatusFailed, r.Status)
	must.StrContains(t, r.Detail, "missing job ID")
	must.Eq(t, migrate.StatusCreated, result(t, rep, "job default/batch").Status)
}

func TestPush_UnreachableTargetFails(t *testing.T) {
	tg := migratetest.NewTarget(t)
	addr := tg.URL
	tg.Close()
	client, err := api.NewClient(&api.Config{Address: addr})
	must.NoError(t, err)
	_, err = (&migrate.Pusher{Client: client}).Push(context.Background(), migratetest.Export())
	must.ErrorContains(t, err, "cannot be reached")
}

func TestParseCSISecrets(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		want  map[string]map[string]string
		fails string
	}{
		{name: "hcl", in: `"default/nfs-a" = { username = "u", password = "p" }`,
			want: map[string]map[string]string{"default/nfs-a": {"username": "u", "password": "p"}}},
		{name: "json", in: `{"team/nfs-b": {"k": "v"}}`,
			want: map[string]map[string]string{"team/nfs-b": {"k": "v"}}},
		{name: "empty", in: ``, want: map[string]map[string]string{}},
		{name: "not a map", in: `"default/x" = "secret-value"`, fails: "not an HCL or JSON map"},
		{name: "syntax", in: `{"default/x": {"k": "secret-value"`, fails: "not an HCL or JSON map"},
		{name: "bad key", in: `"nfs-a" = { k = "v" }`, fails: `not namespace/volume-id: "nfs-a"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := migrate.ParseCSISecrets([]byte(tc.in))
			if tc.fails != "" {
				must.ErrorContains(t, err, tc.fails)
				must.StrNotContains(t, err.Error(), "secret-value")
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.want, got)
		})
	}
}

func TestDetectEncryption(t *testing.T) {
	encrypt := func(r age.Recipient) []byte {
		var buf bytes.Buffer
		w, err := age.Encrypt(&buf, r)
		must.NoError(t, err)
		must.NoError(t, migrate.Encode(w, migratetest.Export()))
		must.NoError(t, w.Close())
		return buf.Bytes()
	}
	pass, err := migrate.PassphraseRecipient("pw")
	must.NoError(t, err)
	hybrid, err := age.GenerateHybridIdentity()
	must.NoError(t, err)
	x25519, err := age.GenerateX25519Identity()
	must.NoError(t, err)

	cases := []struct {
		name  string
		in    []byte
		want  migrate.Encryption
		fails bool
	}{
		{name: "passphrase", in: encrypt(pass), want: migrate.EncryptedToPassphrase},
		{name: "hybrid key", in: encrypt(hybrid.Recipient()), want: migrate.EncryptedToKey},
		{name: "x25519 key", in: encrypt(x25519.Recipient()), want: migrate.EncryptedToKey},
		{name: "plain json", in: []byte(`{"manifest":{}}`), fails: true},
		{name: "empty", in: nil, fails: true},
		{name: "header without end", in: []byte("age-encryption.org/v1\n-> scrypt abc 18\n"), fails: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := migrate.DetectEncryption(bytes.NewReader(tc.in))
			if tc.fails {
				must.ErrorIs(t, err, migrate.ErrDecrypt)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.want, got)
		})
	}
}

func TestPush_ReportsObjectsItCannotRead(t *testing.T) {
	tg := readyTarget(t)
	e := migratetest.Export()
	e.NodePools = append(e.NodePools, json.RawMessage(`"not an object"`))
	e.Variables = append(e.Variables, json.RawMessage(`{"Namespace":"default","Items":{}}`))
	rep := push(t, newPusher(t, tg), e)
	var unread []string
	for _, r := range rep.Results {
		if r.Detail == "the export holds an object that is not the expected JSON" {
			must.Eq(t, migrate.StatusNotCreated, r.Status)
			unread = append(unread, r.Kind)
		}
	}
	must.Eq(t, []string{migrate.KindNodePool, migrate.KindVariable}, unread)
}
