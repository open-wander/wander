// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Task Secrets Tests
//
// Project: Wander
//
// Covers reading secrets from Nomad Variables, served by a fake Variables API
// on the in-memory dialer, and from a Vault dev server: namespaces, KV v1 and
// v2, the wrong engine, value formatting, waiting for missing secrets with the
// Missing event, and stopping when the context ends.
// -------------------------------------------------------------------------------

package secrets

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	vapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/helper/bufconndialer"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"
)

// testNomadToken is the task's Nomad token in every test.
const testNomadToken = "task-nomad-token"

// fakeVariables serves the Variables API on the client's in-memory dialer, as
// the agent does for templates. Each change raises the index, so a waiting
// lookup sees it.
type fakeVariables struct {
	mu     sync.Mutex
	index  uint64
	vars   map[string]map[string]string
	tokens []string
}

func newFakeVariables(t *testing.T, conf *config.Config) *fakeVariables {
	ln, dialer := bufconndialer.New()
	f := &fakeVariables{index: 1, vars: make(map[string]map[string]string)}
	srv := &http.Server{Handler: f, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	conf.TemplateDialer = dialer
	return f
}

func (f *fakeVariables) set(namespace, path string, items map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.index++
	f.vars[namespace+"/"+path] = items
}

func (f *fakeVariables) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, r.Header.Get("X-Nomad-Token"))
	namespace := r.URL.Query().Get("namespace")
	path := strings.TrimPrefix(r.URL.Path, "/v1/var/")
	w.Header().Set("X-Nomad-Index", strconv.FormatUint(f.index, 10))
	items, ok := f.vars[namespace+"/"+path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"Namespace": namespace, "Path": path, "Items": items})
}

// events records the task events Fetch emits.
type events struct {
	mu   sync.Mutex
	msgs []string
}

func (e *events) EmitEvent(ev *structs.TaskEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.msgs = append(e.msgs, ev.Type+": "+ev.DisplayMessage)
}

func (e *events) seen(msg string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Contains(e.msgs, msg)
}

// testSetup returns a client config pointing at a fake Variables API and a
// Vault dev server, which has a KV v1 mount at kv1 beside its KV v2 mount at
// secret.
func testSetup(t *testing.T) (*config.Config, *fakeVariables, *testutil.TestVault) {
	conf := config.DefaultConfig()
	vars := newFakeVariables(t, conf)
	tv := testutil.NewTestVault(t)
	t.Cleanup(tv.Stop)
	conf.VaultConfig = tv.Config
	must.NoError(t, tv.Client.Sys().Mount("kv1", &vapi.MountInput{Type: "kv", Options: map[string]string{"version": "1"}}))
	return conf, vars, tv
}

func testConfig(conf *config.Config, tv *testutil.TestVault, ev *events) *Config {
	return &Config{
		ClientConfig:   conf,
		Events:         ev,
		VaultToken:     tv.RootToken,
		NomadToken:     testNomadToken,
		NomadNamespace: "default",
		EventRate:      50 * time.Millisecond,
	}
}

func nomadSecret(name, path, namespace string) *structs.Secret {
	s := &structs.Secret{Name: name, Provider: structs.SecretProviderNomad, Path: path}
	if namespace != "" {
		s.Config = map[string]any{"namespace": namespace}
	}
	return s
}

func vaultSecret(name, path, engine string) *structs.Secret {
	s := &structs.Secret{Name: name, Provider: structs.SecretProviderVault, Path: path}
	if engine != "" {
		s.Config = map[string]any{"engine": engine}
	}
	return s
}

// Each lookup returns the secret's keys, with values written as Nomad 2.1.1
// writes them. With the wrong engine the secret's own keys are absent, so
// references to them stay literal.
func TestFetch(t *testing.T) {
	ci.Parallel(t)
	conf, vars, tv := testSetup(t)
	vars.set("default", "nomad/jobs/app", map[string]string{"user": "nu"})
	vars.set("other", "shared/app", map[string]string{"user": "ou"})
	_, err := tv.Client.Logical().Write("secret/data/app", map[string]any{"data": map[string]any{"user": "vu"}})
	must.NoError(t, err)
	_, err = tv.Client.Logical().Write("kv1/app", map[string]any{"user": "v1u"})
	must.NoError(t, err)
	_, err = tv.Client.Logical().Write("kv1/types", map[string]any{
		"num": 42, "float": 1.5, "bool": true, "nul": nil,
		"obj": map[string]any{"a": "x", "n": 1}, "list": []any{1, "two"},
	})
	must.NoError(t, err)

	cases := []struct {
		name   string
		secret *structs.Secret
		want   map[string]string
		absent string
	}{
		{name: "nomad", secret: nomadSecret("s", "nomad/jobs/app", ""), want: map[string]string{"user": "nu"}},
		{name: "nomad namespace", secret: nomadSecret("s", "shared/app", "other"), want: map[string]string{"user": "ou"}},
		{name: "kv v2", secret: vaultSecret("s", "secret/app", engineKVv2), want: map[string]string{"user": "vu"}},
		{name: "kv v2 data path", secret: vaultSecret("s", "secret/data/app", engineKVv2), want: map[string]string{"user": "vu"}},
		{name: "kv v1", secret: vaultSecret("s", "kv1/app", ""), want: map[string]string{"user": "v1u"}},
		{name: "kv engine on kv v2", secret: vaultSecret("s", "secret/app", ""), want: map[string]string{"data": "map[user:vu]"}, absent: "user"},
		{name: "kv_v2 engine on kv v1", secret: vaultSecret("s", "kv1/app", engineKVv2), want: map[string]string{}, absent: "user"},
		{name: "values that are not strings", secret: vaultSecret("s", "kv1/types", ""), want: map[string]string{
			"num": "42", "float": "1.5", "bool": "true", "nul": "<no value>",
			"obj": "map[a:x n:1]", "list": "[1 two]",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, leases, err := Fetch(context.Background(), testConfig(conf, tv, &events{}), []*structs.Secret{tc.secret})
			must.NoError(t, err)
			must.SliceEmpty(t, leases)
			for k, v := range tc.want {
				must.Eq(t, v, got["s"][k])
			}
			if tc.absent != "" {
				must.MapNotContainsKey(t, got["s"], tc.absent)
			}
		})
	}

	vars.mu.Lock()
	defer vars.mu.Unlock()
	for _, token := range vars.tokens {
		must.Eq(t, testNomadToken, token)
	}
}

// Secrets are fetched together, and a missing one does not hold back the
// others. The Missing event names only what is still missing, and is emitted
// again when that changes. Two secrets with one lookup both get its value.
func TestFetch_WaitsForMissing(t *testing.T) {
	ci.Parallel(t)
	conf, vars, tv := testSetup(t)
	_, err := tv.Client.Logical().Write("secret/data/app", map[string]any{"data": map[string]any{"user": "vu"}})
	must.NoError(t, err)

	ev := &events{}
	secrets := []*structs.Secret{
		nomadSecret("n", "nomad/jobs/later", ""),
		vaultSecret("v", "secret/later", engineKVv2),
		vaultSecret("p", "secret/app", engineKVv2),
		vaultSecret("p2", "secret/app", engineKVv2),
	}
	type result struct {
		values map[string]map[string]string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		values, _, err := Fetch(context.Background(), testConfig(conf, tv, ev), secrets)
		done <- result{values, err}
	}()

	waitForEvent := func(msg string) {
		must.Wait(t, wait.InitialSuccess(
			wait.BoolFunc(func() bool { return ev.seen(msg) }),
			wait.Timeout(10*time.Second),
			wait.Gap(20*time.Millisecond),
		), must.Sprintf("no event %q", msg))
	}
	waitForEvent("Template: Missing: nomad.var.block(nomad/jobs/later@default.global), vault.read(secret/later)")
	vars.set("default", "nomad/jobs/later", map[string]string{"user": "nl"})
	waitForEvent("Template: Missing: vault.read(secret/later)")
	_, err = tv.Client.Logical().Write("secret/data/later", map[string]any{"data": map[string]any{"user": "vl"}})
	must.NoError(t, err)

	select {
	case r := <-done:
		must.NoError(t, r.err)
		must.Eq(t, map[string]map[string]string{
			"n":  {"user": "nl"},
			"v":  {"user": "vl"},
			"p":  {"user": "vu"},
			"p2": {"user": "vu"},
		}, r.values)
	case <-time.After(30 * time.Second):
		t.Fatal("Fetch did not return after the missing secrets were written")
	}
}

// Fetch stops waiting when its context ends, as when the task is stopped.
func TestFetch_Cancelled(t *testing.T) {
	ci.Parallel(t)
	conf, _, tv := testSetup(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)

	_, _, err := Fetch(ctx, testConfig(conf, tv, &events{}), []*structs.Secret{nomadSecret("n", "nomad/jobs/never", "")})
	must.ErrorIs(t, err, context.Canceled)
}
