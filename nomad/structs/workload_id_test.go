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
		"service name":  func(wi *WorkloadIdentity) { wi.ServiceName = "other" },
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

// TestConsulServiceIdentityName names group and task services, with and
// without a port, from the service name as written.
func TestConsulServiceIdentityName(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		task    *Task
		service *Service
		exp     string
	}{
		{name: "group service", service: &Service{Name: "web", PortLabel: "http"}, exp: "consul-service_web-http"},
		{name: "task service", task: &Task{Name: "t"}, service: &Service{Name: "web", PortLabel: "http"}, exp: "consul-service_t-web-http"},
		{name: "no port", task: &Task{Name: "t"}, service: &Service{Name: "web"}, exp: "consul-service_t-web-"},
		{name: "interpolated", service: &Service{Name: "${NOMAD_META_svc}-grp", PortLabel: "http"}, exp: "consul-service_${NOMAD_META_svc}-grp-http"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.exp, ConsulServiceIdentityName(tc.task, tc.service))
		})
	}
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
		claims := alloc.ToWorkloadIdentityClaims(job, TaskIdentityOwner("t"), wi, "")

		must.Eq(t, "global:default:web-job:g:t:default", claims.Subject)
		must.Eq(t, jwt.ClaimStrings{"nomadproject.io"}, claims.Audience)
		must.True(t, helper.IsUUID(claims.ID), must.Sprintf("jti %q is not a UUID", claims.ID))
		must.Nil(t, claims.ExpiresAt)
		must.Eq(t, "", claims.Issuer)
	})

	t.Run("named", func(t *testing.T) {
		const issuer = "https://wander.example.invalid"
		wi := &WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour}
		claims := alloc.ToWorkloadIdentityClaims(job, TaskIdentityOwner("t"), wi, issuer)

		must.Eq(t, "global:default:web-job:g:t:vault_default", claims.Subject)
		must.Eq(t, jwt.ClaimStrings{"vault.io"}, claims.Audience)
		must.True(t, helper.IsUUID(claims.ID), must.Sprintf("jti %q is not a UUID", claims.ID))
		must.NotNil(t, claims.ExpiresAt)
		must.Eq(t, claims.IssuedAt.Add(time.Hour), claims.ExpiresAt.Time)
		must.Eq(t, issuer, claims.Issuer)

		again := alloc.ToWorkloadIdentityClaims(job, TaskIdentityOwner("t"), wi, issuer)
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
	for range 10000 {
		seen[alloc.ToWorkloadIdentityClaims(job, TaskIdentityOwner("t"), wi, "").ID] = struct{}{}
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

	must.Eq(t, "workloads", alloc.ToWorkloadIdentityClaims(job, TaskIdentityOwner("t"), vaultID, "").VaultRole)
	must.Eq(t, "", alloc.ToWorkloadIdentityClaims(job, TaskIdentityOwner("t"), otherID, "").VaultRole)
	must.Eq(t, "", alloc.ToWorkloadIdentityClaims(nil, TaskIdentityOwner("t"), vaultID, "").VaultRole)

	job.TaskGroups[0].Tasks[0].Vault.Role = ""
	raw, err := json.Marshal(alloc.ToWorkloadIdentityClaims(job, TaskIdentityOwner("t"), vaultID, ""))
	must.NoError(t, err)
	must.StrNotContains(t, string(raw), "vault_role")
}

// TestAllocation_ToWorkloadIdentityClaims_Pinned pins the JSON claim sets of a
// task token and a service token. A task token names its task and no service;
// a service token names its service and no task, with the service in its
// subject.
func TestAllocation_ToWorkloadIdentityClaims_Pinned(t *testing.T) {
	ci.Parallel(t)

	job := &Job{ID: "web-job", Region: "global"}
	alloc := &Allocation{ID: uuid.Generate(), Namespace: DefaultNamespace, JobID: "web-job", TaskGroup: "g"}
	cases := []struct {
		name  string
		owner WorkloadIdentityOwner
		wi    *WorkloadIdentity
		exp   map[string]any
	}{
		{
			name:  "task",
			owner: TaskIdentityOwner("t"),
			wi:    &WorkloadIdentity{Name: "consul_default", Audience: []string{"consul.io"}, TTL: time.Hour},
			exp: map[string]any{
				"nomad_namespace":     "default",
				"nomad_job_id":        "web-job",
				"nomad_allocation_id": alloc.ID,
				"nomad_task":          "t",
				"sub":                 "global:default:web-job:g:t:consul_default",
				"aud":                 []any{"consul.io"},
			},
		},
		{
			name:  "service",
			owner: ServiceIdentityOwner(&Task{Name: "t"}, &Service{Name: "api", PortLabel: "http"}),
			wi:    &WorkloadIdentity{Name: "consul-service_t-api-http", ServiceName: "api", Audience: []string{"consul.io"}, TTL: time.Hour},
			exp: map[string]any{
				"nomad_namespace":     "default",
				"nomad_job_id":        "web-job",
				"nomad_allocation_id": alloc.ID,
				"nomad_service":       "api",
				"sub":                 "global:default:web-job:g:api:consul-service_t-api-http",
				"aud":                 []any{"consul.io"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(alloc.ToWorkloadIdentityClaims(job, tc.owner, tc.wi, ""))
			must.NoError(t, err)
			var got map[string]any
			must.NoError(t, json.Unmarshal(raw, &got))
			// The times and the token ID change on every call
			for _, key := range []string{"iat", "nbf", "exp", "jti"} {
				must.MapContainsKey(t, got, key)
				delete(got, key)
			}
			must.Eq(t, tc.exp, got)
		})
	}
}

// TestAllocation_Copy_SignedIdentities copies an alloc holding a default, a
// task and a service token and replaces all three on the copy. The original
// must keep its tokens.
func TestAllocation_Copy_SignedIdentities(t *testing.T) {
	ci.Parallel(t)

	ref := WorkloadIdentityRef{Owner: TaskIdentityOwner("web"), IdentityName: "vault_default"}
	service := WorkloadIdentityRef{
		Owner:        WorkloadIdentityOwner{Kind: WorkloadIdentityOwnerService, Name: "web/api/http"},
		IdentityName: "consul-service_web-api-http",
	}
	orig := &Allocation{SignedIdentities: map[string]string{"web": "default-token"}}
	orig.SetNamedIdentityToken(ref, "named-token")
	orig.SetNamedIdentityToken(service, "service-token")
	copied := orig.Copy()
	copied.SignedIdentities["web"] = "changed"
	copied.SignedNamedIdentities["web"]["vault_default"] = "changed"
	copied.SignedServiceIdentities["web/api/http"]["consul-service_web-api-http"] = "changed"

	must.Eq(t, "default-token", orig.SignedIdentities["web"])
	must.Eq(t, "named-token", orig.NamedIdentityToken(ref))
	must.Eq(t, "service-token", orig.NamedIdentityToken(service))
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

	web := TaskIdentityOwner("web")
	alloc := &Allocation{
		SignedIdentities: map[string]string{
			"web": testIdentityToken(t, "key-b"),
			"api": testIdentityToken(t, "key-a"),
		},
	}
	alloc.SetNamedIdentityToken(WorkloadIdentityRef{Owner: web, IdentityName: "vault_default"}, testIdentityToken(t, "key-a"))
	alloc.SetNamedIdentityToken(WorkloadIdentityRef{Owner: web, IdentityName: "broken"}, "not-a-token")
	must.Eq(t, []string{"key-a", "key-b"}, alloc.IdentityKeyIDs())
}

// TestAllocation_NamedIdentityTokens stores tokens for two identities of one
// task, one of another and one of a service, then replaces the first. Lookups
// must find each token by ref and by owner, and a copy taken before the
// replacement must keep the old token.
func TestAllocation_NamedIdentityTokens(t *testing.T) {
	ci.Parallel(t)

	web, api := TaskIdentityOwner("web"), TaskIdentityOwner("api")
	service := WorkloadIdentityOwner{Kind: WorkloadIdentityOwnerService, Name: "web"}
	vault := WorkloadIdentityRef{Owner: web, IdentityName: "vault_default"}
	reporter := WorkloadIdentityRef{Owner: web, IdentityName: "reporter"}
	apiVault := WorkloadIdentityRef{Owner: api, IdentityName: "vault_default"}
	serviceRef := WorkloadIdentityRef{Owner: service, IdentityName: "vault_default"}

	alloc := &Allocation{}
	alloc.SetNamedIdentityToken(vault, "vault-1")
	alloc.SetNamedIdentityToken(reporter, "reporter-1")
	alloc.SetNamedIdentityToken(apiVault, "api-vault-1")
	alloc.SetNamedIdentityToken(serviceRef, "service-1")
	before := *alloc
	alloc.SetNamedIdentityToken(vault, "vault-2")

	cases := []struct {
		name string
		ref  WorkloadIdentityRef
		want string
	}{
		{name: "replaced", ref: vault, want: "vault-2"},
		{name: "same owner", ref: reporter, want: "reporter-1"},
		{name: "other owner", ref: apiVault, want: "api-vault-1"},
		{name: "service sharing a task's name", ref: serviceRef, want: "service-1"},
		{name: "unknown identity", ref: WorkloadIdentityRef{Owner: web, IdentityName: "missing"}, want: ""},
		{name: "unknown owner", ref: WorkloadIdentityRef{Owner: TaskIdentityOwner("db"), IdentityName: "vault_default"}, want: ""},
		{name: "unknown kind", ref: WorkloadIdentityRef{Owner: WorkloadIdentityOwner{Kind: "volume", Name: "web"}, IdentityName: "vault_default"}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, alloc.NamedIdentityToken(tc.ref))
		})
	}

	must.Eq(t, map[string]string{"vault_default": "vault-2", "reporter": "reporter-1"}, alloc.NamedIdentityTokens(web))
	must.Eq(t, map[string]string{"vault_default": "service-1"}, alloc.NamedIdentityTokens(service))
	must.Eq(t, map[string]string{}, alloc.NamedIdentityTokens(TaskIdentityOwner("db")))
	must.Eq(t, "vault-1", before.NamedIdentityToken(vault))
}

// TestTaskGroup_NamedIdentities enumerates a group with one task holding two
// named identities, one holding none, and a nil entry. Each identity must come
// back once with its task as owner, in order, and a lookup must find each by
// owner and name, and nothing for a task, identity or kind the group lacks.
func TestTaskGroup_NamedIdentities(t *testing.T) {
	ci.Parallel(t)

	vault := &WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}}
	reporter := testNamedIdentity()
	tg := &TaskGroup{Tasks: []*Task{
		{Name: "web", Identities: []*WorkloadIdentity{vault, reporter}},
		{Name: "sidecar"},
		nil,
	}}
	web := TaskIdentityOwner("web")

	must.Eq(t, []OwnedWorkloadIdentity{
		{Owner: web, Identity: vault},
		{Owner: web, Identity: reporter},
	}, tg.NamedIdentities())

	cases := []struct {
		name string
		ref  WorkloadIdentityRef
		want *WorkloadIdentity
	}{
		{name: "first identity", ref: WorkloadIdentityRef{Owner: web, IdentityName: "vault_default"}, want: vault},
		{name: "second identity", ref: WorkloadIdentityRef{Owner: web, IdentityName: "reporter"}, want: reporter},
		{name: "task without identities", ref: WorkloadIdentityRef{Owner: TaskIdentityOwner("sidecar"), IdentityName: "vault_default"}},
		{name: "unknown identity", ref: WorkloadIdentityRef{Owner: web, IdentityName: "missing"}},
		{name: "unknown task", ref: WorkloadIdentityRef{Owner: TaskIdentityOwner("missing"), IdentityName: "vault_default"}},
		{name: "unknown kind", ref: WorkloadIdentityRef{Owner: WorkloadIdentityOwner{Kind: "other", Name: "web"}, IdentityName: "vault_default"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, tg.NamedIdentity(tc.ref))
		})
	}

	var nilGroup *TaskGroup
	must.SliceEmpty(t, nilGroup.NamedIdentities())
	must.Nil(t, nilGroup.NamedIdentity(WorkloadIdentityRef{Owner: web, IdentityName: "vault_default"}))
	must.Eq(t, `task "web"`, web.String())
}

// TestTaskGroup_NamedIdentities_Services enumerates a group whose task has a
// named identity and whose services cover each case. The task's identity comes
// first, then each signed Consul service's under its own owner, group services
// first; two services whose identity names collide keep separate owners. A
// Consul service without an identity, one whose name is interpolated at
// runtime and a Nomad service are not owners.
func TestTaskGroup_NamedIdentities_Services(t *testing.T) {
	ci.Parallel(t)

	consulID := func(name string) *WorkloadIdentity {
		return &WorkloadIdentity{Name: name, Audience: []string{"consul.io"}, TTL: time.Hour}
	}
	vault := &WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}}
	groupSvc := &Service{Name: "t-web", Provider: ServiceProviderConsul, Identity: consulID("consul-service_t-web-")}
	taskSvc := &Service{Name: "web", Provider: ServiceProviderConsul, Identity: consulID("consul-service_t-web-")}
	bare := &Service{Name: "bare", Provider: ServiceProviderConsul}
	interpolated := &Service{Name: "${NOMAD_META_svc}", Provider: ServiceProviderConsul, Identity: consulID("consul-service_t-${NOMAD_META_svc}-")}
	nomadSvc := &Service{Name: "reporter", Provider: ServiceProviderNomad, Identity: consulID("reporter")}
	task := &Task{Name: "t", Identities: []*WorkloadIdentity{vault}, Services: []*Service{taskSvc, bare, interpolated, nomadSvc}}
	tg := &TaskGroup{Services: []*Service{groupSvc}, Tasks: []*Task{task}}

	groupOwner := ServiceIdentityOwner(nil, groupSvc)
	taskOwner := ServiceIdentityOwner(task, taskSvc)
	must.Eq(t, "/t-web/", groupOwner.Name)
	must.Eq(t, "t/web/", taskOwner.Name)
	must.Eq(t, []OwnedWorkloadIdentity{
		{Owner: TaskIdentityOwner("t"), Identity: vault},
		{Owner: groupOwner, Identity: groupSvc.Identity},
		{Owner: taskOwner, Identity: taskSvc.Identity},
	}, tg.NamedIdentities())

	cases := []struct {
		name string
		ref  WorkloadIdentityRef
		want *WorkloadIdentity
	}{
		{name: "group service", ref: WorkloadIdentityRef{Owner: groupOwner, IdentityName: "consul-service_t-web-"}, want: groupSvc.Identity},
		{name: "task service", ref: WorkloadIdentityRef{Owner: taskOwner, IdentityName: "consul-service_t-web-"}, want: taskSvc.Identity},
		{name: "consul service without an identity", ref: WorkloadIdentityRef{Owner: ServiceIdentityOwner(task, bare), IdentityName: "consul-service_t-bare-"}},
		{name: "interpolated service name", ref: WorkloadIdentityRef{Owner: ServiceIdentityOwner(task, interpolated), IdentityName: interpolated.Identity.Name}},
		{name: "nomad service", ref: WorkloadIdentityRef{Owner: ServiceIdentityOwner(task, nomadSvc), IdentityName: "reporter"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, tg.NamedIdentity(tc.ref))
		})
	}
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

// TestTask_Copy_ConsulIdentityFields copies a task with a consul block and a
// service identity. The copy must share neither with the original.
func TestTask_Copy_ConsulIdentityFields(t *testing.T) {
	ci.Parallel(t)

	orig := &Task{
		Name:     "t",
		Consul:   &Consul{Namespace: "team"},
		Services: []*Service{{Name: "web", Identity: testNamedIdentity()}},
	}
	copied := orig.Copy()
	copied.Consul.Namespace = "other"
	copied.Services[0].Identity.Audience[0] = "changed.example"

	must.Eq(t, "team", orig.Consul.Namespace)
	must.Eq(t, "reporter.example", orig.Services[0].Identity.Audience[0])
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
