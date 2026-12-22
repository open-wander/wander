// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secrets Hook Tests
//
// Project: Wander
//
// Covers where the secrets hook runs among the task's hooks, fetching on the
// task's first start, keeping the values over a task restart, and fetching
// again after a client restart. Covers too the leases of dynamic secrets,
// renewed while the task holds them and revoked after, a failed fetch for a
// starting task and for one restored while running, and a fetch that starts
// again with the task's new token.
// -------------------------------------------------------------------------------

package taskrunner

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	vapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/client/taskenv"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"
)

var (
	_ interfaces.TaskPrestartHook = (*secretsHook)(nil)
	_ interfaces.TaskExitedHook   = (*secretsHook)(nil)
	_ interfaces.TaskStopHook     = (*secretsHook)(nil)
	_ interfaces.TaskUpdateHook   = (*secretsHook)(nil)
	_ interfaces.ShutdownHook     = (*secretsHook)(nil)
)

// The secrets hook runs after the Vault login, whose token it uses, and before
// volume mounts and artifacts, which can use the secrets. A task without
// secrets has no secrets hook.
func TestSecretsHook_Order(t *testing.T) {
	ci.Parallel(t)
	alloc := mock.BatchAlloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Vault = &structs.Vault{Policies: []string{"default"}}

	hookNames := func() []string {
		conf, cleanup := testTaskRunnerConfig(t, alloc, task.Name)
		defer cleanup()
		tr, err := NewTaskRunner(conf)
		must.NoError(t, err)
		names := make([]string, 0, len(tr.runnerHooks))
		for _, h := range tr.runnerHooks {
			names = append(names, h.Name())
		}
		return names
	}

	must.SliceNotContains(t, hookNames(), "secrets")

	task.Secrets = []*structs.Secret{{Name: "s", Provider: structs.SecretProviderVault, Path: "secret/app"}}
	names := hookNames()
	var positions []int
	for _, name := range []string{"vault", "secrets", "volumes", "artifacts"} {
		i := slices.Index(names, name)
		must.NonNegative(t, i, must.Sprintf("no %s hook in %v", name, names))
		positions = append(positions, i)
	}
	must.True(t, slices.IsSorted(positions), must.Sprintf("hook order %v", names))
}

// The hook fetches the secrets on the task's first start, and a task restart
// keeps them. After a client restart, a new hook fetches them again.
func TestSecretsHook_Prestart(t *testing.T) {
	ci.Parallel(t)
	tv := testutil.NewTestVault(t)
	defer tv.Stop()
	write := func(user string) {
		_, err := tv.Client.Logical().Write("secret/data/app", map[string]any{"data": map[string]any{"user": user}})
		must.NoError(t, err)
	}
	write("one")

	conf := config.DefaultConfig()
	conf.VaultConfig = tv.Config
	alloc := mock.Alloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Vault = &structs.Vault{}
	task.Secrets = []*structs.Secret{{
		Name: "s", Provider: structs.SecretProviderVault, Path: "secret/app",
		Config: map[string]any{"engine": "kv_v2"},
	}}
	builder := taskenv.NewBuilder(mock.Node(), alloc, task, "global")
	req := &interfaces.TaskPrestartRequest{Task: task, VaultToken: tv.RootToken}
	newHook := func() *secretsHook {
		return &secretsHook{clientConfig: conf, events: &mockEmitter{}, envBuilder: builder, logger: testlog.HCLogger(t), nomadNamespace: alloc.Job.Namespace}
	}
	user := func() string { return builder.Build().ReplaceEnvAndSecrets("${secret.s.user}") }

	h := newHook()
	must.NoError(t, h.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))
	must.Eq(t, "one", user())

	write("two")
	resp := &interfaces.TaskPrestartResponse{}
	must.NoError(t, h.Prestart(context.Background(), req, resp))
	must.Eq(t, "one", user())
	must.False(t, resp.Done)

	must.NoError(t, newHook().Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))
	must.Eq(t, "two", user())
}

// lockedEmitter records task events, which the hook emits from more than one
// goroutine.
type lockedEmitter struct {
	mu     sync.Mutex
	events []*structs.TaskEvent
}

func (e *lockedEmitter) EmitEvent(ev *structs.TaskEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, ev)
}

// messages returns the messages of the events of type typ.
func (e *lockedEmitter) messages(typ string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, ev := range e.events {
		if ev.Type == typ {
			out = append(out, ev.Message)
		}
	}
	return out
}

// secretsSetup is a test Vault and a task whose secret "db" is read from the
// path the test gives.
type secretsSetup struct {
	tv      *testutil.TestVault
	conf    *config.Config
	task    *structs.Task
	builder *taskenv.Builder
	events  *lockedEmitter
}

func newSecretsSetup(path string, tv *testutil.TestVault) *secretsSetup {
	conf := config.DefaultConfig()
	conf.VaultConfig = tv.Config
	alloc := mock.Alloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Vault = &structs.Vault{}
	task.Secrets = []*structs.Secret{{Name: "db", Provider: structs.SecretProviderVault, Path: path}}
	return &secretsSetup{
		tv:      tv,
		conf:    conf,
		task:    task,
		builder: taskenv.NewBuilder(mock.Node(), alloc, task, "global"),
		events:  &lockedEmitter{},
	}
}

// startVault starts a test Vault that the test stops when it ends.
func startVault(t *testing.T) *testutil.TestVault {
	tv := testutil.NewTestVault(t)
	t.Cleanup(tv.Stop)
	return tv
}

// hook returns a new secrets hook for the task, as a client process makes
// one, for a task that is running or not.
func (s *secretsSetup) hook(t *testing.T, running bool) *secretsHook {
	return &secretsHook{
		clientConfig:   s.conf,
		events:         s.events,
		envBuilder:     s.builder,
		logger:         testlog.HCLogger(t),
		nomadNamespace: "default",
		running:        func() bool { return running },
	}
}

// prestart runs the hook's Prestart with the root token and the hook state
// saved before, and returns the state to save.
func (s *secretsSetup) prestart(t *testing.T, h *secretsHook, previous map[string]string) map[string]string {
	resp := &interfaces.TaskPrestartResponse{}
	req := &interfaces.TaskPrestartRequest{Task: s.task, VaultToken: s.tv.RootToken, PreviousState: previous}
	must.NoError(t, h.Prestart(context.Background(), req, resp))
	return resp.State
}

// value returns a key of secret "db" as the task environment has it.
func (s *secretsSetup) value(key string) string {
	return s.builder.Build().ReplaceEnvAndSecrets("${secret.db." + key + "}")
}

// leaseAlive reports whether Vault still holds the lease.
func leaseAlive(tv *testutil.TestVault, id string) bool {
	_, err := tv.Client.Sys().Lookup(id)
	return err == nil
}

// The lease of a dynamic secret is saved in the hook state, renewed past its
// TTL while the task runs and over a task restart, and revoked when the task
// stops for good.
func TestSecretsHook_Leases(t *testing.T) {
	ci.Parallel(t)
	tv := startVault(t)
	dyn := tv.MountDynamicSecrets(t, "dyn", 2*time.Second, time.Hour)
	s := newSecretsSetup(dyn.CredsPath, tv)
	h := s.hook(t, false)

	state := s.prestart(t, h, nil)
	accessor := s.value("accessor_id")
	must.Eq(t, []string{accessor}, dyn.Created())
	lease := state[secretsStateLeases]
	must.StrHasPrefix(t, dyn.CredsPath+"/", lease)

	time.Sleep(5 * time.Second)
	must.True(t, leaseAlive(tv, lease))
	must.Eq(t, state, s.prestart(t, h, state))
	must.Eq(t, accessor, s.value("accessor_id"))

	must.NoError(t, h.Stop(context.Background(), &interfaces.TaskStopRequest{}, &interfaces.TaskStopResponse{}))
	must.False(t, leaseAlive(tv, lease))
	must.Eq(t, []string{accessor}, dyn.Revoked())
}

// A lease that can no longer be renewed is a task event, and the next task
// start fetches the secret again, with a new lease.
func TestSecretsHook_LeaseEnded(t *testing.T) {
	ci.Parallel(t)
	tv := startVault(t)
	dyn := tv.MountDynamicSecrets(t, "dyn", 2*time.Second, 4*time.Second)
	s := newSecretsSetup(dyn.CredsPath, tv)
	h := s.hook(t, false)
	first := s.prestart(t, h, nil)
	accessor := s.value("accessor_id")

	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool { return len(s.events.messages(structs.TaskHookMessage)) > 0 }),
		wait.Timeout(15*time.Second),
		wait.Gap(100*time.Millisecond),
	))
	must.Eq(t, []string{`secrets: the Vault lease of secret "db" can no longer be renewed, so the next task start fetches it again`},
		s.events.messages(structs.TaskHookMessage))

	second := s.prestart(t, h, first)
	must.NotEq(t, accessor, s.value("accessor_id"))
	must.NotEq(t, first[secretsStateLeases], second[secretsStateLeases])
	must.Len(t, 2, dyn.Created())
}

// After a client restart the hook fetches new credentials. A task restored
// while running still holds the old ones, so their lease is renewed until the
// task exits and then revoked. A task that is not running starts with the new
// ones, so the old lease is revoked at once.
func TestSecretsHook_RestoredLeases(t *testing.T) {
	ci.Parallel(t)
	for _, running := range []bool{true, false} {
		t.Run(fmt.Sprintf("running=%v", running), func(t *testing.T) {
			tv := startVault(t)
			ttl := time.Minute
			if running {
				ttl = 2 * time.Second
			}
			dyn := tv.MountDynamicSecrets(t, "dyn", ttl, time.Hour)
			s := newSecretsSetup(dyn.CredsPath, tv)

			before := s.hook(t, false)
			saved := s.prestart(t, before, nil)
			before.Shutdown()
			oldAccessor := s.value("accessor_id")
			old := saved[secretsStateLeases]

			h := s.hook(t, running)
			state := s.prestart(t, h, saved)
			must.NotEq(t, oldAccessor, s.value("accessor_id"))
			if !running {
				must.MapNotContainsKey(t, state, secretsStateHeld)
				must.False(t, leaseAlive(tv, old))
				must.Eq(t, []string{oldAccessor}, dyn.Revoked())
				return
			}

			must.Eq(t, old, state[secretsStateHeld])
			time.Sleep(5 * time.Second)
			must.True(t, leaseAlive(tv, old))
			must.NoError(t, h.Exited(context.Background(), &interfaces.TaskExitedRequest{}, &interfaces.TaskExitedResponse{}))
			must.False(t, leaseAlive(tv, old))
			must.True(t, leaseAlive(tv, state[secretsStateLeases]))
			must.MapNotContainsKey(t, s.prestart(t, h, state), secretsStateHeld)
		})
	}
}

// A fetch that fails fails a starting task. For a task restored while running
// the hook names the failure in one event and tries again until it succeeds,
// so the task keeps running.
func TestSecretsHook_FetchFailure(t *testing.T) {
	ci.Parallel(t)
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprintf("running=%v", running), func(t *testing.T) {
			s := newSecretsSetup("secret/app", startVault(t))
			s.task.Secrets[0].Config = map[string]any{"engine": "kv_v2"}
			s.conf.TemplateConfig.VaultRetry = &config.RetryConfig{
				Attempts:   new(1),
				Backoff:    new(10 * time.Millisecond),
				MaxBackoff: new(10 * time.Millisecond),
			}
			h := s.hook(t, running)
			req := &interfaces.TaskPrestartRequest{Task: s.task, VaultToken: s.tv.RootToken}
			if !running {
				must.Error(t, h.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))
				return
			}

			done := make(chan error, 1)
			go func() { done <- h.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}) }()
			must.Wait(t, wait.InitialSuccess(
				wait.BoolFunc(func() bool { return len(s.events.messages(structs.TaskHookMessage)) > 0 }),
				wait.Timeout(10*time.Second),
				wait.Gap(50*time.Millisecond),
			))
			_, err := s.tv.Client.Logical().Write("secret/data/app", map[string]any{"data": map[string]any{"user": "one"}})
			must.NoError(t, err)
			select {
			case err := <-done:
				must.NoError(t, err)
			case <-time.After(30 * time.Second):
				t.Fatal("the hook did not retry the fetch")
			}
			must.Eq(t, "one", s.value("user"))
			must.Len(t, 1, s.events.messages(structs.TaskHookMessage))
		})
	}
}

// A fetch still waiting with a token that cannot read the secret starts
// again when the task's token changes, and reads it with the new one.
func TestSecretsHook_TokenChange(t *testing.T) {
	ci.Parallel(t)
	s := newSecretsSetup("secret/app", startVault(t))
	s.task.Secrets[0].Config = map[string]any{"engine": "kv_v2"}
	_, err := s.tv.Client.Logical().Write("secret/data/app", map[string]any{"data": map[string]any{"user": "one"}})
	must.NoError(t, err)
	denied, err := s.tv.Client.Auth().Token().Create(&vapi.TokenCreateRequest{Policies: []string{"default"}})
	must.NoError(t, err)

	h := s.hook(t, false)
	req := &interfaces.TaskPrestartRequest{Task: s.task, VaultToken: denied.Auth.ClientToken}
	done := make(chan error, 1)
	go func() { done <- h.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}) }()
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.inflight != nil
		}),
		wait.Timeout(10*time.Second),
		wait.Gap(50*time.Millisecond),
	))
	time.Sleep(time.Second)

	must.NoError(t, h.Update(context.Background(), &interfaces.TaskUpdateRequest{VaultToken: s.tv.RootToken}, &interfaces.TaskUpdateResponse{}))
	select {
	case err := <-done:
		must.NoError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("the fetch did not start again with the new token")
	}
	must.Eq(t, "one", s.value("user"))
}
