// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package taskrunner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/client/taskenv"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// pluginSecretsHook returns a hook for a task with the given secrets, on a
// client whose secrets plugin directory holds one plugin, plug, running body.
func pluginSecretsHook(t *testing.T, body string, running bool, secrets ...*structs.Secret) (*secretsHook, *structs.Task, *mockEmitter) {
	t.Helper()
	common := t.TempDir()
	dir := config.SecretsPluginDir(common)
	must.NoError(t, os.Mkdir(dir, 0o755))
	p := filepath.Join(dir, "plug")
	must.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	must.NoError(t, os.Chmod(p, 0o755))

	conf := config.DefaultConfig()
	conf.CommonPluginDir = common
	alloc := mock.Alloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Secrets = secrets
	events := &mockEmitter{}
	h := &secretsHook{
		clientConfig:   conf,
		events:         events,
		envBuilder:     taskenv.NewBuilder(mock.Node(), alloc, task, "global"),
		logger:         testlog.HCLogger(t),
		jobID:          alloc.Job.ID,
		nomadNamespace: alloc.Job.Namespace,
		running:        func() bool { return running },
	}
	return h, task, events
}

// Plugin secrets are fetched one at a time in the task's order, and a
// plugin secret's env can use the secrets before it but not those after it.
func TestSecretsHook_Plugins(t *testing.T) {
	ci.Parallel(t)
	calls := filepath.Join(t.TempDir(), "calls")
	h, task, _ := pluginSecretsHook(t,
		`echo "$2 FROM=$FROM LATER=$LATER JOB=$NOMAD_JOB_ID NS=$NOMAD_NAMESPACE" >> '`+calls+`'; echo "{\"result\": {\"k\": \"v-$2\"}}"`,
		false,
		&structs.Secret{Name: "p1", Provider: "plug", Path: "first"},
		&structs.Secret{Name: "p2", Provider: "plug", Path: "second", Env: map[string]string{
			"FROM": "${secret.p1.k}", "LATER": "${secret.p3.k}",
		}},
		&structs.Secret{Name: "p3", Provider: "plug", Path: "third"},
	)

	req := &interfaces.TaskPrestartRequest{Task: task}
	must.NoError(t, h.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))

	b, err := os.ReadFile(calls)
	must.NoError(t, err)
	job, ns := h.jobID, h.nomadNamespace
	must.Eq(t, fmt.Sprintf("first FROM= LATER= JOB=%[1]s NS=%[2]s\n"+
		"second FROM=v-first LATER=${secret.p3.k} JOB=%[1]s NS=%[2]s\n"+
		"third FROM= LATER= JOB=%[1]s NS=%[2]s\n", job, ns), string(b))
	must.Eq(t, "v-first v-second v-third", h.envBuilder.Build().ReplaceEnvAndSecrets("${secret.p1.k} ${secret.p2.k} ${secret.p3.k}"))
}

// A secret's env that could make the plugin run other code never reaches the
// plugin, and the task gets an event naming what was dropped.
func TestSecretsHook_Plugins_UnsafeEnv(t *testing.T) {
	ci.Parallel(t)
	out := filepath.Join(t.TempDir(), "env")
	h, task, events := pluginSecretsHook(t,
		`/usr/bin/env > '`+out+`'; echo '{"result": {"k": "v"}}'`,
		false,
		&structs.Secret{Name: "s", Provider: "plug", Path: "p", Env: map[string]string{
			"TOKEN": "t", "LD_PRELOAD": "/tmp/x.so", "BASH_ENV": "/tmp/x.sh",
		}},
	)

	must.NoError(t, h.Prestart(context.Background(), &interfaces.TaskPrestartRequest{Task: task}, &interfaces.TaskPrestartResponse{}))

	b, err := os.ReadFile(out)
	must.NoError(t, err)
	must.StrContains(t, string(b), "TOKEN=t\n")
	must.StrNotContains(t, string(b), "LD_PRELOAD")
	must.StrNotContains(t, string(b), "BASH_ENV")
	must.Len(t, 1, events.events)
	must.Eq(t, structs.TaskHookMessage, events.events[0].Type)
	must.Eq(t, `secrets: secret "s": env BASH_ENV, LD_PRELOAD not given to the plugin`, events.events[0].Message)
	must.Eq(t, "v", h.envBuilder.Build().ReplaceEnvAndSecrets("${secret.s.k}"))
}

// A plugin failure fails a task that is starting, with Nomad 2.1.1's texts
// and the secret values in a plugin's error redacted.
func TestSecretsHook_Plugins_Failure(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		body     string
		provider string
		err      string
	}{
		{name: "plugin error", body: `echo '{"error": "token TOPSECRET rejected"}'`, provider: "plug",
			err: `provider "plug" for secret "s" response contained error: "token [redacted] rejected"`},
		{name: "invalid output", body: `echo nope`, provider: "plug",
			err: `failed executing plugin "plug" for secret "s": invalid character 'o' in literal null (expecting 'u')`},
		{name: "missing plugin", body: `true`, provider: "gone",
			err: "1 error occurred:\n\t* plugin not found: \"gone\"\n\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, task, events := pluginSecretsHook(t, tc.body, false, &structs.Secret{
				Name: "s", Provider: tc.provider, Path: "p", Env: map[string]string{"TOKEN": "TOPSECRET"},
			})
			err := h.Prestart(context.Background(), &interfaces.TaskPrestartRequest{Task: task}, &interfaces.TaskPrestartResponse{})
			must.EqError(t, err, tc.err)
			must.MapEmpty(t, h.values)
			must.SliceEmpty(t, events.events)
		})
	}
}

// A task whose fetch fails part of the way keeps the secrets fetched before
// the failure, and its next start fetches only the rest.
func TestSecretsHook_Plugins_FailurePartWay(t *testing.T) {
	ci.Parallel(t)
	tmp := t.TempDir()
	calls, marker := filepath.Join(tmp, "calls"), filepath.Join(tmp, "failed-once")
	h, task, _ := pluginSecretsHook(t,
		`echo "$2" >> '`+calls+`'
if [ "$2" = second ] && [ ! -e '`+marker+`' ]; then : > '`+marker+`'; echo '{"error": "down"}'; else echo "{\"result\": {\"k\": \"v-$2\"}}"; fi`,
		false,
		&structs.Secret{Name: "p1", Provider: "plug", Path: "first"},
		&structs.Secret{Name: "p2", Provider: "plug", Path: "second"},
	)
	req := &interfaces.TaskPrestartRequest{Task: task}

	must.Error(t, h.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))
	must.False(t, h.restored)
	must.NoError(t, h.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))
	must.True(t, h.restored)

	b, err := os.ReadFile(calls)
	must.NoError(t, err)
	must.Eq(t, "first\nsecond\nsecond\n", string(b))
	must.Eq(t, "v-first v-second", h.envBuilder.Build().ReplaceEnvAndSecrets("${secret.p1.k} ${secret.p2.k}"))
}

// After a client restart, a plugin failure leaves the running task running:
// the hook names the failure in one event and tries again until it succeeds.
func TestSecretsHook_Plugins_RestoredTaskRetries(t *testing.T) {
	ci.Parallel(t)
	marker := filepath.Join(t.TempDir(), "failed-once")
	h, task, events := pluginSecretsHook(t,
		`if [ -e '`+marker+`' ]; then echo '{"result": {"k": "v"}}'; else : > '`+marker+`'; echo '{"error": "down"}'; fi`,
		true,
		&structs.Secret{Name: "s", Provider: "plug", Path: "p"},
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	must.NoError(t, h.Prestart(ctx, &interfaces.TaskPrestartRequest{Task: task}, &interfaces.TaskPrestartResponse{}))
	must.True(t, h.restored)
	must.Eq(t, "v", h.envBuilder.Build().ReplaceEnvAndSecrets("${secret.s.k}"))
	must.Len(t, 1, events.events)
	must.Eq(t, structs.TaskHookMessage, events.events[0].Type)
	must.Eq(t, `secrets: provider "plug" for secret "s" response contained error: "down"`, events.events[0].Message)
}

// A restored task stopped while the hook waits to try again ends the wait
// without an error.
func TestSecretsHook_Plugins_RestoredTaskStopped(t *testing.T) {
	ci.Parallel(t)
	h, task, _ := pluginSecretsHook(t, `echo '{"error": "down"}'`, true,
		&structs.Secret{Name: "s", Provider: "plug", Path: "p"})

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	must.NoError(t, h.Prestart(ctx, &interfaces.TaskPrestartRequest{Task: task}, &interfaces.TaskPrestartResponse{}))
	must.False(t, h.restored)
}
