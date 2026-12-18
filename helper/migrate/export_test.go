// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/helper/migrate"
	"github.com/open-wander/wander/helper/migrate/migratetest"
	"github.com/shoenig/test/must"
)

func exportFrom(t *testing.T, src *migratetest.Source) *migrate.Export {
	t.Helper()
	client, err := api.NewClient(&api.Config{Address: src.URL, SecretID: migratetest.Token})
	must.NoError(t, err)
	x := &migrate.Exporter{
		Client:          client,
		Address:         src.URL,
		ExporterVersion: "0.3.0",
		Now:             func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.FixedZone("x", 3600)) },
	}
	e, err := x.Export(context.Background())
	must.NoError(t, err)
	return e
}

func encoded(t *testing.T, e *migrate.Export) string {
	t.Helper()
	var buf bytes.Buffer
	must.NoError(t, migrate.Encode(&buf, e))
	return buf.String()
}

func TestExport(t *testing.T) {
	cases := []struct {
		name   string
		routes func(map[string]migratetest.Response)
		check  func(t *testing.T, e *migrate.Export)
	}{
		{
			name: "full export",
			check: func(t *testing.T, e *migrate.Export) {
				m := e.Manifest
				must.Eq(t, "2.0.6", m.SourceVersion)
				must.Eq(t, "0.3.0", m.ExporterVersion)
				must.Eq(t, time.UTC, m.ExportedAt.Location())
				must.Eq(t, time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC), m.ExportedAt)
				must.Eq(t, migrate.Counts{
					Namespaces: 2, NodePools: 3, ACLPolicies: 1, ACLRoles: 1, Variables: 1,
					HostVolumes: 1, CSIVolumes: 1, Jobs: 2, Tokens: 1,
					CSIVolumesWithSecrets: 1, SkippedChildJobs: 1,
				}, m.Counts)
				must.SliceEmpty(t, e.Unreadable)
				must.Eq(t, []string{migrate.NoteCSIPlugins}, m.Notes)

				// Fields Wander's own types lack are kept.
				must.StrContains(t, string(e.Namespaces[1]), "FutureNamespaceField")
				must.StrContains(t, string(e.Jobs[0].JSON), "FutureJobField")

				// Variable values are exported; they are inside the encryption.
				must.StrContains(t, string(e.Variables[0]), migratetest.VariableValue)
				must.StrContains(t, string(e.ACLPolicies[0]), "Rules")

				web := e.Jobs[0]
				must.Eq(t, "web", web.ID)
				must.Eq(t, uint64(3), web.Version)
				must.True(t, web.HasSubmission())
				must.StrContains(t, string(web.Submission), `"Format":"hcl2"`)
			},
		},
		{
			name: "csi volume keeps the registration fields and drops secrets",
			check: func(t *testing.T, e *migrate.Export) {
				must.Len(t, 1, e.CSIVolumes)
				v := e.CSIVolumes[0]
				must.True(t, v.SecretsRequired)
				var fields map[string]json.RawMessage
				must.NoError(t, json.Unmarshal(v.Volume, &fields))
				for _, f := range []string{"ID", "Name", "Namespace", "PluginID", "ExternalID",
					"RequestedCapabilities", "MountOptions", "Topologies", "Capacity", "Parameters", "Context"} {
					must.MapContainsKey(t, fields, f)
				}
				must.MapNotContainsKey(t, fields, "Secrets")
				must.MapNotContainsKey(t, fields, "Allocations")
				must.StrNotContains(t, encoded(t, e), migratetest.CSISecretValue)
			},
		},
		{
			name: "csi volume without secrets",
			routes: func(r map[string]migratetest.Response) {
				r["/v1/volume/csi/csi-1?namespace=default"] = migratetest.Response{
					Body: `{"ID":"csi-1","PluginID":"p","Secrets":{}}`,
				}
			},
			check: func(t *testing.T, e *migrate.Export) {
				must.False(t, e.CSIVolumes[0].SecretsRequired)
				must.Eq(t, 0, e.Manifest.Counts.CSIVolumesWithSecrets)
			},
		},
		{
			name: "csi volume that is not an object is listed",
			routes: func(r map[string]migratetest.Response) {
				r["/v1/volume/csi/csi-1?namespace=default"] = migratetest.Response{Body: `["csi-1"]`}
			},
			check: func(t *testing.T, e *migrate.Export) {
				must.SliceEmpty(t, e.CSIVolumes)
				must.Len(t, 1, e.Unreadable)
				must.Eq(t, migrate.KindCSIVolume, e.Unreadable[0].Kind)
				must.SliceEmpty(t, e.Manifest.Notes)
			},
		},
		{
			name: "unreadable role is listed by name",
			routes: func(r map[string]migratetest.Response) {
				r["/v1/acl/role/role-1"] = migratetest.Response{Status: http.StatusForbidden}
			},
			check: func(t *testing.T, e *migrate.Export) {
				must.Eq(t, 0, e.Manifest.Counts.ACLRoles)
				must.Len(t, 1, e.Unreadable)
				must.Eq(t, "ops", e.Unreadable[0].Name)
			},
		},
		{
			name: "forbidden namespace is listed as unreadable",
			routes: func(r map[string]migratetest.Response) {
				for _, k := range []string{
					"/v1/vars?namespace=team",
					"/v1/volumes?namespace=team&type=host",
					"/v1/volumes?namespace=team&type=csi",
					"/v1/jobs?namespace=team",
				} {
					r[k] = migratetest.Response{Status: http.StatusForbidden}
				}
			},
			check: func(t *testing.T, e *migrate.Export) {
				must.Len(t, 4, e.Unreadable)
				kinds := map[string]bool{}
				for _, u := range e.Unreadable {
					must.Eq(t, "team", u.Namespace)
					must.Eq(t, "permission denied (HTTP 403)", u.Reason)
					kinds[u.Kind] = true
				}
				must.Eq(t, map[string]bool{
					migrate.KindVariable: true, migrate.KindHostVolume: true,
					migrate.KindCSIVolume: true, migrate.KindJob: true,
				}, kinds)
				must.Eq(t, 4, e.Manifest.Counts.Unreadable)
				// The rest of the export goes on.
				must.Eq(t, 2, e.Manifest.Counts.Jobs)
				must.StrNotContains(t, encoded(t, e), "denied "+migratetest.VariableValue)
			},
		},
		{
			name: "missing submission falls back to the json job",
			check: func(t *testing.T, e *migrate.Export) {
				batch := e.Jobs[1]
				must.Eq(t, "batch", batch.ID)
				must.False(t, batch.HasSubmission())
				must.StrContains(t, string(batch.JSON), `"ID":"batch"`)
				must.SliceEmpty(t, e.Unreadable)
			},
		},
		{
			name: "submission failing other than 404 is listed and the job kept",
			routes: func(r map[string]migratetest.Response) {
				r["/v1/job/web/submission?namespace=default&version=3"] = migratetest.Response{Status: http.StatusInternalServerError}
			},
			check: func(t *testing.T, e *migrate.Export) {
				must.Eq(t, 2, e.Manifest.Counts.Jobs)
				must.False(t, e.Jobs[0].HasSubmission())
				must.Len(t, 1, e.Unreadable)
				must.Eq(t, migrate.KindJobSubmission, e.Unreadable[0].Kind)
				must.Eq(t, "web", e.Unreadable[0].Name)
			},
		},
		{
			name: "token list holds no ids",
			check: func(t *testing.T, e *migrate.Export) {
				must.Len(t, 1, e.Tokens)
				tok := e.Tokens[0]
				must.Eq(t, "deployer", tok.Name)
				must.Eq(t, "client", tok.Type)
				must.Eq(t, []string{"readonly"}, tok.Policies)
				must.Eq(t, []string{"ops"}, tok.Roles)
				must.True(t, tok.Global)
				must.NotNil(t, tok.ExpirationTime)
				out := encoded(t, e)
				must.StrNotContains(t, out, migratetest.AccessorID)
				must.StrNotContains(t, out, migratetest.SecretID)
				must.StrNotContains(t, strings.ToLower(out), "accessor")
				must.StrNotContains(t, strings.ToLower(out), "secretid")
			},
		},
		{
			name: "endpoints the source lacks are listed",
			routes: func(r map[string]migratetest.Response) {
				delete(r, "/v1/node/pools")
				delete(r, "/v1/volumes?namespace=default&type=host")
				delete(r, "/v1/volumes?namespace=team&type=host")
				delete(r, "/v1/agent/self")
			},
			check: func(t *testing.T, e *migrate.Export) {
				must.Eq(t, "", e.Manifest.SourceVersion)
				must.Eq(t, 0, e.Manifest.Counts.NodePools)
				must.Eq(t, 0, e.Manifest.Counts.HostVolumes)
				must.Len(t, 4, e.Unreadable)
				must.Eq(t, migrate.KindSource, e.Unreadable[0].Kind)
				must.StrContains(t, e.Unreadable[0].Reason, "HTTP 404")
			},
		},
		{
			name: "namespace list unreadable falls back to the default namespace",
			routes: func(r map[string]migratetest.Response) {
				r["/v1/namespaces"] = migratetest.Response{Status: http.StatusForbidden}
			},
			check: func(t *testing.T, e *migrate.Export) {
				must.Eq(t, 0, e.Manifest.Counts.Namespaces)
				must.Eq(t, 2, e.Manifest.Counts.Jobs)
				must.Eq(t, 1, e.Manifest.Counts.Variables)
				must.Len(t, 1, e.Unreadable)
				must.Eq(t, migrate.KindNamespace, e.Unreadable[0].Kind)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := migratetest.NewSource(t)
			if tc.routes != nil {
				tc.routes(src.Routes)
			}
			e := exportFrom(t, src)
			tc.check(t, e)
			for _, m := range src.Methods() {
				must.Eq(t, http.MethodGet, m)
			}
		})
	}
}

func TestExport_UnreachableSourceFails(t *testing.T) {
	src := migratetest.NewSource(t)
	addr := src.URL
	src.Close()

	client, err := api.NewClient(&api.Config{Address: addr, SecretID: migratetest.Token})
	must.NoError(t, err)
	_, err = (&migrate.Exporter{Client: client, Address: addr}).Export(context.Background())
	must.Error(t, err)
	must.StrNotContains(t, err.Error(), migratetest.Token)
}

func TestRedactAddress(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://nomad.example:4646", "https://nomad.example:4646"},
		{"https://user:pass@nomad.example:4646/?token=x#f", "https://nomad.example:4646/"},
		{"::not a url", ""},
	}
	for _, tc := range cases {
		must.Eq(t, tc.want, migrate.RedactAddress(tc.in))
	}
}
