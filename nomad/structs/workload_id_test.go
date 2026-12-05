// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"crypto/ed25519"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/shoenig/test/must"
)

func TestWorkloadIdentity_Equal(t *testing.T) {
	ci.Parallel(t)

	var orig *WorkloadIdentity

	newWI := orig.Copy()
	must.Equal(t, orig, newWI)

	orig = &WorkloadIdentity{}
	must.NotEqual(t, orig, newWI)

	newWI = &WorkloadIdentity{}
	must.Equal(t, orig, newWI)

	orig.Env = true
	must.NotEqual(t, orig, newWI)

	newWI.Env = true
	must.Equal(t, orig, newWI)

	newWI.File = true
	must.NotEqual(t, orig, newWI)
}

// testNamedIdentity returns a named identity with every field set.
func testNamedIdentity() *WorkloadIdentity {
	return &WorkloadIdentity{
		Name:         "reporter",
		Audience:     []string{"reporter.example"},
		ChangeMode:   "signal",
		ChangeSignal: "SIGHUP",
		Env:          true,
		File:         true,
		Filepath:     "local/reporter.jwt",
		TTL:          time.Hour,
	}
}

// TestWorkloadIdentity_Equal_NamedFields changes one named identity field at a
// time. Each change must make the identities unequal.
func TestWorkloadIdentity_Equal_NamedFields(t *testing.T) {
	ci.Parallel(t)

	cases := map[string]func(*WorkloadIdentity){
		"name":          func(wi *WorkloadIdentity) { wi.Name = "other" },
		"audience":      func(wi *WorkloadIdentity) { wi.Audience = []string{"other.example"} },
		"change mode":   func(wi *WorkloadIdentity) { wi.ChangeMode = "restart" },
		"change signal": func(wi *WorkloadIdentity) { wi.ChangeSignal = "SIGUSR1" },
		"filepath":      func(wi *WorkloadIdentity) { wi.Filepath = "local/other.jwt" },
		"ttl":           func(wi *WorkloadIdentity) { wi.TTL = time.Minute },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			changed := testNamedIdentity()
			change(changed)
			must.Equal(t, testNamedIdentity(), testNamedIdentity())
			must.NotEqual(t, testNamedIdentity(), changed)
		})
	}
}

// TestWorkloadIdentity_Copy_NamedFields copies a named identity with every
// field set. The copy must hold the same values and its own audience slice.
func TestWorkloadIdentity_Copy_NamedFields(t *testing.T) {
	ci.Parallel(t)

	orig := testNamedIdentity()
	copied := orig.Copy()
	must.True(t, reflect.DeepEqual(orig, copied), must.Sprintf("copy %+v differs from %+v", copied, orig))

	copied.Audience[0] = "changed.example"
	must.Eq(t, "reporter.example", orig.Audience[0])
}

// TestTask_Canonicalize_DefaultIdentity canonicalizes tasks with and without an
// identity block. Each task must end with a default identity named "default"
// with the nomadproject.io audience and its other fields kept, and named
// identities must stay as written.
func TestTask_Canonicalize_DefaultIdentity(t *testing.T) {
	ci.Parallel(t)

	job := &Job{Name: "j", Namespace: DefaultNamespace}
	tg := &TaskGroup{Name: "g"}
	named := func() []*WorkloadIdentity {
		return []*WorkloadIdentity{{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour}}
	}

	cases := []struct {
		name       string
		identity   *WorkloadIdentity
		identities []*WorkloadIdentity
		want       *WorkloadIdentity
	}{
		{
			name: "no identity",
			want: &WorkloadIdentity{Name: "default", Audience: []string{"nomadproject.io"}},
		},
		{
			name:     "unnamed with its own audience",
			identity: &WorkloadIdentity{Audience: []string{"probe.example"}, Env: true, File: true},
			want:     &WorkloadIdentity{Name: "default", Audience: []string{"nomadproject.io"}, Env: true, File: true},
		},
		{
			name:     "named default",
			identity: &WorkloadIdentity{Name: "default", Env: true},
			want:     &WorkloadIdentity{Name: "default", Audience: []string{"nomadproject.io"}, Env: true},
		},
		{
			name:       "named identities",
			identities: named(),
			want:       &WorkloadIdentity{Name: "default", Audience: []string{"nomadproject.io"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := &Task{Name: "t", Identity: tc.identity, Identities: tc.identities}
			task.Canonicalize(job, tg)
			must.Eq(t, tc.want, task.Identity)
			if tc.identities != nil {
				must.Eq(t, named(), task.Identities)
			}
		})
	}
}

// TestTask_Validate_Identities validates canonicalized tasks that each have one
// identity problem. Each must fail with that problem's message, wrapped as
// Identity "<name>" is invalid where it belongs to one identity, and a task with
// valid identities must pass.
func TestTask_Validate_Identities(t *testing.T) {
	ci.Parallel(t)

	job := &Job{Name: "j", Namespace: DefaultNamespace}
	tg := &TaskGroup{Name: "g", EphemeralDisk: &EphemeralDisk{SizeMB: 200}}
	newTask := func(identity *WorkloadIdentity, identities ...*WorkloadIdentity) *Task {
		task := &Task{
			Name:       "web",
			Driver:     "docker",
			Resources:  &Resources{CPU: 100, MemoryMB: 100},
			LogConfig:  DefaultLogConfig(),
			Identity:   identity,
			Identities: identities,
		}
		task.Canonicalize(job, tg)
		return task
	}
	named := func(name string) *WorkloadIdentity {
		return &WorkloadIdentity{Name: name, Audience: []string{"x"}, TTL: time.Hour}
	}

	cases := []struct {
		name    string
		task    *Task
		wantErr []string
	}{
		{
			name: "valid",
			task: newTask(&WorkloadIdentity{Env: true}, named("a"), &WorkloadIdentity{
				Name:         "b",
				Audience:     []string{"x"},
				TTL:          time.Hour,
				File:         true,
				Filepath:     "local/b.jwt",
				ChangeMode:   "signal",
				ChangeSignal: "SIGHUP",
			}),
		},
		{
			name:    "ttl on default",
			task:    newTask(&WorkloadIdentity{TTL: time.Hour}),
			wantErr: []string{`Identity "default" is invalid`, "ttl for default identity not yet supported"},
		},
		{
			name:    "ttl below minimum",
			task:    newTask(nil, &WorkloadIdentity{Name: "a", Audience: []string{"x"}, TTL: 30 * time.Second}),
			wantErr: []string{`Identity "a" is invalid`, "ttl must be at least 1m0s"},
		},
		{
			name:    "bad name",
			task:    newTask(nil, named("a/b")),
			wantErr: []string{`Identity "a/b" is invalid`, `invalid name "a/b". Must match regex ^[a-zA-Z0-9-_]{1,128}$`},
		},
		{
			name:    "signal without change_signal",
			task:    newTask(nil, &WorkloadIdentity{Name: "a", Audience: []string{"x"}, TTL: time.Hour, ChangeMode: "signal"}),
			wantErr: []string{`Identity "a" is invalid`, `change_signal must be specified when using change_mode="signal"`},
		},
		{
			name:    "bad change mode",
			task:    newTask(nil, &WorkloadIdentity{Name: "a", Audience: []string{"x"}, TTL: time.Hour, ChangeMode: "bogus"}),
			wantErr: []string{`Identity "a" is invalid`, `invalid change_mode "bogus": must be one of noop, restart, signal`},
		},
		{
			name:    "filepath escapes the allocation",
			task:    newTask(nil, &WorkloadIdentity{Name: "a", Audience: []string{"x"}, TTL: time.Hour, File: true, Filepath: "../../escape.jwt"}),
			wantErr: []string{`Identity "a" is invalid`, "filepath must stay inside the task directory"},
		},
		{
			name:    "filepath into the shared alloc directory",
			task:    newTask(nil, &WorkloadIdentity{Name: "a", Audience: []string{"x"}, TTL: time.Hour, File: true, Filepath: "../alloc/b.jwt"}),
			wantErr: []string{`Identity "a" is invalid`, "filepath must stay inside the task directory"},
		},
		{
			name:    "duplicate names",
			task:    newTask(nil, named("a"), named("a")),
			wantErr: []string{`identity "a" is declared more than once`},
		},
		{
			name:    "named without audience",
			task:    newTask(nil, &WorkloadIdentity{Name: "a", TTL: time.Hour}),
			wantErr: []string{`Identity "a" is invalid`, "aud must be set on a named identity"},
		},
		{
			name:    "second unnamed identity",
			task:    newTask(&WorkloadIdentity{}, &WorkloadIdentity{}),
			wantErr: []string{`only one default identity is allowed, unnamed or named "default"`},
		},
		{
			name:    "unnamed and named default",
			task:    newTask(&WorkloadIdentity{}, &WorkloadIdentity{Name: "default"}),
			wantErr: []string{`only one default identity is allowed, unnamed or named "default"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.task.Validate(JobTypeService, tg)
			if len(tc.wantErr) == 0 {
				must.NoError(t, err)
				return
			}
			for _, want := range tc.wantErr {
				must.ErrorContains(t, err, want)
			}
		})
	}
}

// TestTask_Warnings_Identities collects warnings for tasks with one identity
// each. A named identity without a TTL, or with env and a change mode other than
// restart, must warn with the matching message, and the default identity must
// not warn.
func TestTask_Warnings_Identities(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		task     *Task
		wantWarn string
	}{
		{
			name:     "no ttl",
			task:     &Task{Identities: []*WorkloadIdentity{{Name: "a", Audience: []string{"x"}}}},
			wantWarn: "Identity[a] identities without an expiration are insecure",
		},
		{
			name: "env with signal",
			task: &Task{Identities: []*WorkloadIdentity{{
				Name: "a", Audience: []string{"x"}, TTL: time.Hour, Env: true, ChangeMode: "signal", ChangeSignal: "SIGHUP",
			}}},
			wantWarn: `Identity[a] using env=true without change_mode="restart" may result in task not getting updated identity`,
		},
		{
			name: "env with noop",
			task: &Task{Identities: []*WorkloadIdentity{{
				Name: "a", Audience: []string{"x"}, TTL: time.Hour, Env: true, ChangeMode: "noop",
			}}},
			wantWarn: `Identity[a] using env=true without change_mode="restart" may result in task not getting updated identity`,
		},
		{
			name: "env with restart",
			task: &Task{Identities: []*WorkloadIdentity{{
				Name: "a", Audience: []string{"x"}, TTL: time.Hour, Env: true, ChangeMode: "restart",
			}}},
		},
		{
			name: "default identity",
			task: &Task{Identity: &WorkloadIdentity{Name: "default", Audience: []string{"nomadproject.io"}, Env: true}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.task.Warnings()
			if tc.wantWarn == "" {
				must.NoError(t, err)
				return
			}
			must.ErrorContains(t, err, tc.wantWarn)
		})
	}
}

// TestAllocation_ToWorkloadIdentityClaims builds claims for an alloc's default
// identity without an issuer and for a named identity with one. Both must have
// the subject region:namespace:job:group:task:name, the identity's audience, and
// a fresh UUID token ID. The named claims must expire one TTL after issue and
// carry the issuer, and the default claims must have neither.
func TestAllocation_ToWorkloadIdentityClaims(t *testing.T) {
	ci.Parallel(t)

	job := &Job{ID: "web-job", Region: "global"}
	alloc := &Allocation{ID: uuid.Generate(), Namespace: DefaultNamespace, JobID: "web-job", TaskGroup: "g"}

	t.Run("default", func(t *testing.T) {
		wi := &WorkloadIdentity{Name: "default", Audience: []string{"nomadproject.io"}}
		claims := alloc.ToWorkloadIdentityClaims(job, "t", wi, "")

		must.Eq(t, "global:default:web-job:g:t:default", claims.Subject)
		must.Eq(t, jwt.ClaimStrings{"nomadproject.io"}, claims.Audience)
		must.True(t, helper.IsUUID(claims.ID), must.Sprintf("jti %q is not a UUID", claims.ID))
		must.Nil(t, claims.ExpiresAt)
		must.Eq(t, "", claims.Issuer)
	})

	t.Run("named", func(t *testing.T) {
		const issuer = "https://wander.example.invalid"
		wi := &WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour}
		claims := alloc.ToWorkloadIdentityClaims(job, "t", wi, issuer)

		must.Eq(t, "global:default:web-job:g:t:vault_default", claims.Subject)
		must.Eq(t, jwt.ClaimStrings{"vault.io"}, claims.Audience)
		must.True(t, helper.IsUUID(claims.ID), must.Sprintf("jti %q is not a UUID", claims.ID))
		must.NotNil(t, claims.ExpiresAt)
		must.Eq(t, claims.IssuedAt.Add(time.Hour), claims.ExpiresAt.Time)
		must.Eq(t, issuer, claims.Issuer)

		again := alloc.ToWorkloadIdentityClaims(job, "t", wi, issuer)
		must.NotEq(t, claims.ID, again.ID)
	})
}

// TestAllocation_ToWorkloadIdentityClaims_UniqueJTI builds claims for the same
// identity 10,000 times. Every token gets its own jti.
func TestAllocation_ToWorkloadIdentityClaims_UniqueJTI(t *testing.T) {
	ci.Parallel(t)

	job := &Job{ID: "web-job", Region: "global"}
	alloc := &Allocation{ID: uuid.Generate(), Namespace: DefaultNamespace, JobID: "web-job", TaskGroup: "g"}
	wi := &WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour}

	seen := make(map[string]struct{}, 10000)
	for i := 0; i < 10000; i++ {
		seen[alloc.ToWorkloadIdentityClaims(job, "t", wi, "").ID] = struct{}{}
	}
	must.MapLen(t, 10000, seen)
}

// TestAllocation_ToWorkloadIdentityClaims_VaultRole builds claims for a task
// whose vault block sets a role. Only the vault_default token carries vault_role,
// and a task without a role leaves the claim out of the JSON.
func TestAllocation_ToWorkloadIdentityClaims_VaultRole(t *testing.T) {
	ci.Parallel(t)

	vaultID := &WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}}
	otherID := &WorkloadIdentity{Name: "reporter", Audience: []string{"reporter.example"}}
	job := &Job{ID: "web-job", Region: "global", TaskGroups: []*TaskGroup{{
		Name:  "g",
		Tasks: []*Task{{Name: "t", Vault: &Vault{Role: "workloads", Cluster: VaultDefaultCluster}}},
	}}}
	alloc := &Allocation{ID: uuid.Generate(), Namespace: DefaultNamespace, JobID: "web-job", TaskGroup: "g"}

	must.Eq(t, "workloads", alloc.ToWorkloadIdentityClaims(job, "t", vaultID, "").VaultRole)
	must.Eq(t, "", alloc.ToWorkloadIdentityClaims(job, "t", otherID, "").VaultRole)
	must.Eq(t, "", alloc.ToWorkloadIdentityClaims(nil, "t", vaultID, "").VaultRole)

	job.TaskGroups[0].Tasks[0].Vault.Role = ""
	raw, err := json.Marshal(alloc.ToWorkloadIdentityClaims(job, "t", vaultID, ""))
	must.NoError(t, err)
	must.StrNotContains(t, string(raw), "vault_role")
}

// TestAllocation_Copy_SignedIdentities copies an alloc holding a default and a
// named token and replaces both tokens on the copy. The original must keep its
// tokens.
func TestAllocation_Copy_SignedIdentities(t *testing.T) {
	ci.Parallel(t)

	orig := &Allocation{
		SignedIdentities:      map[string]string{"web": "default-token"},
		SignedNamedIdentities: map[string]map[string]string{"web": {"vault_default": "named-token"}},
	}
	copied := orig.Copy()
	copied.SignedIdentities["web"] = "changed"
	copied.SignedNamedIdentities["web"]["vault_default"] = "changed"

	must.Eq(t, "default-token", orig.SignedIdentities["web"])
	must.Eq(t, "named-token", orig.SignedNamedIdentities["web"]["vault_default"])
}

// testIdentityToken returns a token signed with a throwaway Ed25519 key that
// names keyID in its kid header.
func testIdentityToken(t *testing.T, keyID string) string {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	must.NoError(t, err)
	token := jwt.New(jwt.SigningMethodEdDSA)
	token.Header["kid"] = keyID
	signed, err := token.SignedString(key)
	must.NoError(t, err)
	return signed
}

// TestAllocation_IdentityKeyIDs reads the key IDs of an alloc whose tokens were
// signed under key-b once and key-a twice, plus one malformed token. It must
// return key-a and key-b, once each and sorted.
func TestAllocation_IdentityKeyIDs(t *testing.T) {
	ci.Parallel(t)

	alloc := &Allocation{
		SignedIdentities: map[string]string{
			"web": testIdentityToken(t, "key-b"),
			"api": testIdentityToken(t, "key-a"),
		},
		SignedNamedIdentities: map[string]map[string]string{
			"web": {"vault_default": testIdentityToken(t, "key-a"), "broken": "not-a-token"},
		},
	}
	must.Eq(t, []string{"key-a", "key-b"}, alloc.IdentityKeyIDs())
}

// TestTask_Copy_Identities copies a task with a named identity and changes the
// copy's audience. The original must keep its audience.
func TestTask_Copy_Identities(t *testing.T) {
	ci.Parallel(t)

	orig := &Task{Name: "t", Identities: []*WorkloadIdentity{testNamedIdentity()}}
	copied := orig.Copy()
	copied.Identities[0].Audience[0] = "changed.example"

	must.Eq(t, "reporter.example", orig.Identities[0].Audience[0])
}

// TestTask_GetIdentity looks identities up by name on a task with a default and
// a named identity. Both are found, an unknown name or nil task gives nil.
func TestTask_GetIdentity(t *testing.T) {
	ci.Parallel(t)

	def := &WorkloadIdentity{Name: WorkloadIdentityDefaultName}
	vault := &WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}}
	task := &Task{Identity: def, Identities: []*WorkloadIdentity{nil, vault}}

	must.Eq(t, def, task.GetIdentity(WorkloadIdentityDefaultName))
	must.Eq(t, vault, task.GetIdentity("vault_default"))
	must.Nil(t, task.GetIdentity("consul_default"))
	must.Nil(t, (*Task)(nil).GetIdentity("vault_default"))
}
