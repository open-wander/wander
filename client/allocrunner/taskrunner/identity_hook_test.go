// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocdir"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	trstate "github.com/open-wander/wander/client/allocrunner/taskrunner/state"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/client/identitytoken"
	cstate "github.com/open-wander/wander/client/state"
	"github.com/open-wander/wander/client/taskenv"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

var _ interfaces.TaskPrestartHook = (*identityHook)(nil)
var _ interfaces.TaskUpdateHook = (*identityHook)(nil)
var _ interfaces.TaskStopHook = (*identityHook)(nil)

// See task_runner_test.go:TestTaskRunner_IdentityHook

// TestIdentityHook_PrestartRacesAllocUpdate runs the identity hook's Prestart
// while alloc updates replace the task runner's alloc and task. Under -race the
// race detector must report nothing.
func TestIdentityHook_PrestartRacesAllocUpdate(t *testing.T) {
	ci.Parallel(t)

	alloc := mock.BatchAlloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Identity = &structs.WorkloadIdentity{Env: true}
	alloc.SignedIdentities = map[string]string{task.Name: "token"}

	tr := &TaskRunner{
		identityTokens: identitytoken.NewTokens(),
		taskName:       task.Name,
		alloc:          alloc,
		task:           task,
		envBuilder:     taskenv.NewBuilder(mock.Node(), alloc, task, "global"),
	}
	hook := newIdentityHook(tr, testlog.HCLogger(t))
	req := &interfaces.TaskPrestartRequest{
		TaskDir: &allocdir.TaskDir{SecretsDir: t.TempDir()},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			updated := alloc.Copy()
			tr.setAlloc(updated, updated.Job.TaskGroups[0].Tasks[0])
		}
	}()
	for range 100 {
		resp := &interfaces.TaskPrestartResponse{}
		must.NoError(t, hook.Prestart(context.Background(), req, resp))
	}
	<-done
}

// TestIdentityHook_Prestart_NamedIdentities starts a task whose default identity
// has a filepath and whose named identities ask for a file, a file at a filepath
// plus env, and neither. Each token must land only where its identity asks, and
// only the env identity may add to the hook env.
func TestIdentityHook_Prestart_NamedIdentities(t *testing.T) {
	ci.Parallel(t)

	alloc := mock.BatchAlloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Identity = &structs.WorkloadIdentity{Name: "default", File: true, Filepath: "local/default.jwt"}
	task.Identities = []*structs.WorkloadIdentity{
		{Name: "vault_default", File: true},
		{Name: "reporter", File: true, Filepath: "local/reporter.jwt", Env: true},
		{Name: "silent"},
	}
	alloc.SignedIdentities = map[string]string{task.Name: "default-token"}
	testSetNamedTokens(alloc, task.Name, map[string]string{
		"vault_default": "vault-token",
		"reporter":      "reporter-token",
		"silent":        "silent-token",
	})

	tr := &TaskRunner{
		identityTokens: identitytoken.NewTokens(),
		taskName:       task.Name,
		alloc:          alloc,
		task:           task,
		envBuilder:     taskenv.NewBuilder(mock.Node(), alloc, task, "global"),
	}
	hook := newIdentityHook(tr, testlog.HCLogger(t))
	taskDir := t.TempDir()
	req := &interfaces.TaskPrestartRequest{
		TaskDir: &allocdir.TaskDir{AllocDir: filepath.Dir(taskDir), Dir: taskDir, SecretsDir: filepath.Join(taskDir, "secrets")},
	}
	resp := &interfaces.TaskPrestartResponse{}
	must.NoError(t, hook.Prestart(context.Background(), req, resp))

	readToken := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(taskDir, rel))
		must.NoError(t, err)
		return string(b)
	}
	must.Eq(t, "default-token", readToken("local/default.jwt"))
	must.Eq(t, "vault-token", readToken("secrets/nomad_vault_default.jwt"))
	must.Eq(t, "reporter-token", readToken("local/reporter.jwt"))
	for _, rel := range []string{"secrets/nomad_token", "secrets/nomad_reporter.jwt", "secrets/nomad_silent.jwt"} {
		must.FileNotExists(t, filepath.Join(taskDir, rel))
	}
	must.Eq(t, map[string]string{"NOMAD_TOKEN_reporter": "reporter-token"}, resp.Env)
}

// TestIdentityHook_Prestart_FilepathSymlinkEscape starts a task whose named
// identity file sits under local/d, which the task has replaced with a symlink
// to a directory outside the allocation. Prestart must fail and write nothing
// outside the allocation.
func TestIdentityHook_Prestart_FilepathSymlinkEscape(t *testing.T) {
	ci.Parallel(t)

	alloc := mock.BatchAlloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Identities = []*structs.WorkloadIdentity{{Name: "reporter", File: true, Filepath: "local/d/token"}}
	testSetNamedTokens(alloc, task.Name, map[string]string{"reporter": "reporter-token"})

	allocDir := t.TempDir()
	taskDir := filepath.Join(allocDir, task.Name)
	must.NoError(t, os.MkdirAll(filepath.Join(taskDir, "local"), 0o755))
	outside := t.TempDir()
	must.NoError(t, os.Symlink(outside, filepath.Join(taskDir, "local", "d")))

	tr := &TaskRunner{
		identityTokens: identitytoken.NewTokens(),
		taskName:       task.Name,
		alloc:          alloc,
		task:           task,
		envBuilder:     taskenv.NewBuilder(mock.Node(), alloc, task, "global"),
	}
	hook := newIdentityHook(tr, testlog.HCLogger(t))
	req := &interfaces.TaskPrestartRequest{TaskDir: &allocdir.TaskDir{
		AllocDir:   allocDir,
		Dir:        taskDir,
		SecretsDir: filepath.Join(taskDir, "secrets"),
	}}
	must.Error(t, hook.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))

	entries, err := os.ReadDir(outside)
	must.NoError(t, err)
	must.SliceEmpty(t, entries)
}

// TestIdentityHook_Prestart_SiblingTaskSymlink plants a relative symlink in the
// task directory that points at a sibling task's directory inside the same
// alloc. Prestart must fail and leave the sibling's directory untouched.
func TestIdentityHook_Prestart_SiblingTaskSymlink(t *testing.T) {
	ci.Parallel(t)

	alloc := mock.BatchAlloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Identities = []*structs.WorkloadIdentity{{Name: "reporter", File: true, Filepath: "local/d/token"}}
	testSetNamedTokens(alloc, task.Name, map[string]string{"reporter": "reporter-token"})

	allocDir := t.TempDir()
	taskDir := filepath.Join(allocDir, task.Name)
	sibling := filepath.Join(allocDir, "sibling", "local")
	must.NoError(t, os.MkdirAll(filepath.Join(taskDir, "local"), 0o755))
	must.NoError(t, os.MkdirAll(sibling, 0o755))
	must.NoError(t, os.Symlink(filepath.Join("..", "..", "sibling", "local"), filepath.Join(taskDir, "local", "d")))

	tr := &TaskRunner{
		identityTokens: identitytoken.NewTokens(),
		taskName:       task.Name,
		alloc:          alloc,
		task:           task,
		envBuilder:     taskenv.NewBuilder(mock.Node(), alloc, task, "global"),
	}
	hook := newIdentityHook(tr, testlog.HCLogger(t))
	req := &interfaces.TaskPrestartRequest{TaskDir: &allocdir.TaskDir{
		AllocDir:   allocDir,
		Dir:        taskDir,
		SecretsDir: filepath.Join(taskDir, "secrets"),
	}}
	must.Error(t, hook.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))

	entries, err := os.ReadDir(sibling)
	must.NoError(t, err)
	must.SliceEmpty(t, entries)
}

// fakeLifecycle records restarts and signals, and reports the task running as
// set.
type fakeLifecycle struct {
	running  bool
	restarts int
	signals  []string
}

// Restart records a restart.
func (f *fakeLifecycle) Restart(context.Context, *structs.TaskEvent, bool) error {
	f.restarts++
	return nil
}

// Signal records the signal name.
func (f *fakeLifecycle) Signal(_ *structs.TaskEvent, signal string) error {
	f.signals = append(f.signals, signal)
	return nil
}

// Kill does nothing, since the identity hook never kills a task itself.
func (f *fakeLifecycle) Kill(context.Context, *structs.TaskEvent) error {
	return nil
}

// IsRunning reports whether the task is running, as set.
func (f *fakeLifecycle) IsRunning() bool {
	return f.running
}

// testSetNamedTokens stores tokens, keyed by identity name, on the alloc as the
// plan applier signs them for the task.
func testSetNamedTokens(alloc *structs.Allocation, task string, tokens map[string]string) {
	for name, token := range tokens {
		ref := structs.WorkloadIdentityRef{Owner: structs.TaskIdentityOwner(task), IdentityName: name}
		alloc.SetNamedIdentityToken(ref, token)
	}
}

// testExpiringToken returns a token signed with a throwaway Ed25519 key that
// expires at exp.
func testExpiringToken(t *testing.T, exp time.Time) string {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	must.NoError(t, err)
	claims := jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(exp)}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
	must.NoError(t, err)
	return signed
}

// testRenewableHook starts an identity hook on a running task with one named
// identity that asks for a file and env, with the given change mode, holding a
// token that expires in an hour, and no renewer. It returns the hook, its
// lifecycle, the alloc and the task directory.
func testRenewableHook(t *testing.T, changeMode, changeSignal string) (*identityHook, *fakeLifecycle, *structs.Allocation, string) {
	t.Helper()
	return testStartedHook(t, changeMode, changeSignal, time.Now().Add(time.Hour), nil)
}

// testStartedHook is testRenewableHook with the token expiring at exp, renew as
// the task runner's renewer, and a 10ms renewal backoff.
func testStartedHook(t *testing.T, changeMode, changeSignal string, exp time.Time, renew config.RenewIdentitiesFn) (*identityHook, *fakeLifecycle, *structs.Allocation, string) {
	t.Helper()
	alloc := mock.BatchAlloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Identities = []*structs.WorkloadIdentity{{
		Name:         "vault_default",
		File:         true,
		Env:          true,
		TTL:          time.Hour,
		ChangeMode:   changeMode,
		ChangeSignal: changeSignal,
	}}
	testSetNamedTokens(alloc, task.Name, map[string]string{"vault_default": testExpiringToken(t, exp)})

	tr := &TaskRunner{
		identityTokens:  identitytoken.NewTokens(),
		allocID:         alloc.ID,
		taskName:        task.Name,
		alloc:           alloc,
		task:            task,
		envBuilder:      taskenv.NewBuilder(mock.Node(), alloc, task, "global"),
		renewIdentities: renew,
		stateDB:         cstate.NewMemDB(testlog.HCLogger(t)),
		localState:      trstate.NewLocalState(),
	}
	lc := &fakeLifecycle{running: true}
	hook := newIdentityHook(tr, testlog.HCLogger(t))
	hook.lifecycle = lc
	hook.renewBackoff = 10 * time.Millisecond

	taskDir := t.TempDir()
	req := &interfaces.TaskPrestartRequest{
		TaskDir: &allocdir.TaskDir{AllocDir: filepath.Dir(taskDir), Dir: taskDir, SecretsDir: filepath.Join(taskDir, "secrets")},
	}
	resp := &interfaces.TaskPrestartResponse{}
	must.NoError(t, hook.Prestart(context.Background(), req, resp))
	tr.envBuilder.SetHookEnv(hook.Name(), resp.Env)
	return hook, lc, alloc, taskDir
}

// testUpdateToken sends the hook an alloc update carrying token for the named
// identity testRenewableHook sets up.
func testUpdateToken(t *testing.T, hook *identityHook, alloc *structs.Allocation, token string) {
	t.Helper()
	updated := alloc.Copy()
	updated.SetNamedIdentityToken(structs.WorkloadIdentityRef{Owner: hook.owner(), IdentityName: "vault_default"}, token)
	req := &interfaces.TaskUpdateRequest{Alloc: updated}
	must.NoError(t, hook.Update(context.Background(), req, &interfaces.TaskUpdateResponse{}))
}

// testTokenState returns the named identity's token as its file and the task
// env hold it.
func testTokenState(t *testing.T, hook *identityHook, taskDir string) (string, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(taskDir, "secrets", "nomad_vault_default.jwt"))
	must.NoError(t, err)
	return string(b), hook.tr.envBuilder.Build().Map()["NOMAD_TOKEN_vault_default"]
}

// TestIdentityHook_Update_NewerToken updates a running task with a token that
// expires later, once per change mode. The file and env must hold the new token,
// and the task must be left alone, signalled or restarted as its mode says.
func TestIdentityHook_Update_NewerToken(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name         string
		changeMode   string
		changeSignal string
		wantSignals  []string
		wantRestarts int
	}{
		{name: "noop", changeMode: structs.ChangeModeNoop},
		{name: "signal", changeMode: structs.ChangeModeSignal, changeSignal: "SIGHUP", wantSignals: []string{"SIGHUP"}},
		{name: "restart", changeMode: structs.ChangeModeRestart, wantRestarts: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hook, lc, alloc, taskDir := testRenewableHook(t, tc.changeMode, tc.changeSignal)
			renewed := testExpiringToken(t, time.Now().Add(2*time.Hour))
			testUpdateToken(t, hook, alloc, renewed)

			file, env := testTokenState(t, hook, taskDir)
			must.Eq(t, renewed, file)
			must.Eq(t, renewed, env)
			must.Eq(t, tc.wantSignals, lc.signals)
			must.Eq(t, tc.wantRestarts, lc.restarts)
		})
	}
}

// TestIdentityHook_PublishesTokens starts a task with a named identity and then
// updates it with a token that expires later. The task runner hands out each
// current token by name, so another hook such as Vault's can read it.
func TestIdentityHook_PublishesTokens(t *testing.T) {
	ci.Parallel(t)

	hook, _, alloc, _ := testRenewableHook(t, structs.ChangeModeNoop, "")
	first := alloc.NamedIdentityToken(structs.WorkloadIdentityRef{Owner: hook.owner(), IdentityName: "vault_default"})
	must.Eq(t, first, hook.tr.identityTokens.Get("vault_default"))

	renewed := testExpiringToken(t, time.Now().Add(2*time.Hour))
	testUpdateToken(t, hook, alloc, renewed)
	must.Eq(t, renewed, hook.tr.identityTokens.Get("vault_default"))
	must.Eq(t, "", hook.tr.identityTokens.Get("unknown"))
}

// TestIdentityHook_Update_OlderToken updates a running task with a token that
// expires sooner than its current one. The file and env must keep the current
// token, and the task must not be signalled.
func TestIdentityHook_Update_OlderToken(t *testing.T) {
	ci.Parallel(t)

	hook, lc, alloc, taskDir := testRenewableHook(t, structs.ChangeModeSignal, "SIGHUP")
	current := alloc.NamedIdentityToken(structs.WorkloadIdentityRef{Owner: hook.owner(), IdentityName: "vault_default"})
	testUpdateToken(t, hook, alloc, testExpiringToken(t, time.Now().Add(30*time.Minute)))

	file, env := testTokenState(t, hook, taskDir)
	must.Eq(t, current, file)
	must.Eq(t, current, env)
	must.SliceEmpty(t, lc.signals)
}

// TestIdentityHook_Update_NotRunning updates a task that is not running with a
// token that expires later. The file must hold the new token, and no signal may
// be sent.
func TestIdentityHook_Update_NotRunning(t *testing.T) {
	ci.Parallel(t)

	hook, lc, alloc, taskDir := testRenewableHook(t, structs.ChangeModeSignal, "SIGHUP")
	lc.running = false
	renewed := testExpiringToken(t, time.Now().Add(2*time.Hour))
	testUpdateToken(t, hook, alloc, renewed)

	file, _ := testTokenState(t, hook, taskDir)
	must.Eq(t, renewed, file)
	must.SliceEmpty(t, lc.signals)
}

// fakeRenewer renews identities with tokens that expire ttl after each call,
// after first returning each error in errs, one per call. It counts calls and
// keeps the refs of the last call and the last token it issued.
type fakeRenewer struct {
	t     *testing.T
	ttl   time.Duration
	mu    sync.Mutex
	errs  []error
	calls int
	refs  []*structs.WorkloadIdentityRef
	last  string
}

// renew is the fake's config.RenewIdentitiesFn.
func (f *fakeRenewer) renew(_ *structs.Allocation, refs []*structs.WorkloadIdentityRef) ([]*structs.SignedWorkloadIdentity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.refs = refs
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return nil, err
	}
	signed := make([]*structs.SignedWorkloadIdentity, 0, len(refs))
	for _, ref := range refs {
		f.last = testExpiringToken(f.t, time.Now().Add(f.ttl))
		signed = append(signed, &structs.SignedWorkloadIdentity{WorkloadIdentityRef: *ref, Token: f.last})
	}
	return signed, nil
}

// state returns the call count, the refs of the last call and the last token
// issued.
func (f *fakeRenewer) state() (int, []*structs.WorkloadIdentityRef, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.refs, f.last
}

// testWaitRenewed waits up to 5 seconds for the named identity's token file to
// hold the last token the renewer issued.
func testWaitRenewed(t *testing.T, renewer *fakeRenewer, taskDir string) {
	t.Helper()
	path := filepath.Join(taskDir, "secrets", "nomad_vault_default.jwt")
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool {
			_, _, last := renewer.state()
			b, err := os.ReadFile(path)
			return err == nil && last != "" && string(b) == last
		}),
		wait.Timeout(5*time.Second),
		wait.Gap(20*time.Millisecond),
	))
}

// TestIdentityHook_Renew_BeforeExpiry starts a task whose renewable token has 2
// seconds left. The hook must renew it once and write the renewed token, and a
// second Prestart, as on a task restart, must keep the renewed token over the
// older one still on the alloc.
func TestIdentityHook_Renew_BeforeExpiry(t *testing.T) {
	ci.Parallel(t)

	renewer := &fakeRenewer{t: t, ttl: time.Hour}
	hook, _, _, taskDir := testStartedHook(t, structs.ChangeModeNoop, "", time.Now().Add(2*time.Second), renewer.renew)
	defer hook.Stop(context.Background(), &interfaces.TaskStopRequest{}, &interfaces.TaskStopResponse{})

	testWaitRenewed(t, renewer, taskDir)
	calls, refs, renewed := renewer.state()
	must.Eq(t, 1, calls)
	must.Eq(t, []*structs.WorkloadIdentityRef{{Owner: hook.owner(), TaskName: hook.owner().Name, IdentityName: "vault_default"}}, refs)

	req := &interfaces.TaskPrestartRequest{
		TaskDir: &allocdir.TaskDir{AllocDir: filepath.Dir(taskDir), Dir: taskDir, SecretsDir: filepath.Join(taskDir, "secrets")},
	}
	must.NoError(t, hook.Prestart(context.Background(), req, &interfaces.TaskPrestartResponse{}))
	file, _ := testTokenState(t, hook, taskDir)
	must.Eq(t, renewed, file)
}

// TestIdentityHook_Renew_SavesTokens starts a task whose renewable token has 2
// seconds left. After the renewal, the client state database holds the renewed
// token in the hook's saved data, since Raft never stores it.
func TestIdentityHook_Renew_SavesTokens(t *testing.T) {
	ci.Parallel(t)

	renewer := &fakeRenewer{t: t, ttl: time.Hour}
	hook, _, alloc, taskDir := testStartedHook(t, structs.ChangeModeNoop, "", time.Now().Add(2*time.Second), renewer.renew)
	defer hook.Stop(context.Background(), &interfaces.TaskStopRequest{}, &interfaces.TaskStopResponse{})

	testWaitRenewed(t, renewer, taskDir)
	_, _, renewed := renewer.state()

	saved, _, err := hook.tr.stateDB.GetTaskRunnerState(alloc.ID, hook.taskName)
	must.NoError(t, err)
	must.NotNil(t, saved)
	must.Eq(t, renewed, saved.Hooks[hook.Name()].Data["vault_default"])
}

// TestIdentityHook_Prestart_RestoresSavedToken runs Prestart on a fresh hook,
// as after a client restart, with a renewed token in its saved state and an
// older first token on the alloc. The file and env hold the renewed token, and
// Prestart returns it to be saved again.
func TestIdentityHook_Prestart_RestoresSavedToken(t *testing.T) {
	ci.Parallel(t)

	first, _, _, taskDir := testRenewableHook(t, structs.ChangeModeNoop, "")
	renewed := testExpiringToken(t, time.Now().Add(2*time.Hour))

	hook := newIdentityHook(first.tr, testlog.HCLogger(t))
	hook.lifecycle = &fakeLifecycle{running: true}
	req := &interfaces.TaskPrestartRequest{
		TaskDir:       &allocdir.TaskDir{AllocDir: filepath.Dir(taskDir), Dir: taskDir, SecretsDir: filepath.Join(taskDir, "secrets")},
		PreviousState: map[string]string{"vault_default": renewed},
	}
	resp := &interfaces.TaskPrestartResponse{}
	must.NoError(t, hook.Prestart(context.Background(), req, resp))
	hook.tr.envBuilder.SetHookEnv(hook.Name(), resp.Env)

	file, env := testTokenState(t, hook, taskDir)
	must.Eq(t, renewed, file)
	must.Eq(t, renewed, env)
	must.Eq(t, renewed, resp.State["vault_default"])
}

// TestIdentityHook_Renew_RetriesRecoverable starts a task whose renewable token
// has 400ms left, against a renewer that fails once with a recoverable error.
// The hook must retry after its backoff and write the renewed token.
func TestIdentityHook_Renew_RetriesRecoverable(t *testing.T) {
	ci.Parallel(t)

	renewer := &fakeRenewer{
		t:    t,
		ttl:  time.Hour,
		errs: []error{structs.NewRecoverableError(errors.New("no cluster leader"), true)},
	}
	hook, _, _, taskDir := testStartedHook(t, structs.ChangeModeNoop, "", time.Now().Add(400*time.Millisecond), renewer.renew)
	defer hook.Stop(context.Background(), &interfaces.TaskStopRequest{}, &interfaces.TaskStopResponse{})

	testWaitRenewed(t, renewer, taskDir)
	calls, _, _ := renewer.state()
	must.Eq(t, 2, calls)
}

// TestIdentityHook_Renew_StopsOnUnrecoverable starts a task whose renewable
// token has 400ms left, against a renewer that fails once with an error that is
// not recoverable. The hook must call the renewer once and not again.
func TestIdentityHook_Renew_StopsOnUnrecoverable(t *testing.T) {
	ci.Parallel(t)

	renewer := &fakeRenewer{t: t, ttl: time.Hour, errs: []error{errors.New("alloc is terminal")}}
	hook, _, _, _ := testStartedHook(t, structs.ChangeModeNoop, "", time.Now().Add(400*time.Millisecond), renewer.renew)
	defer hook.Stop(context.Background(), &interfaces.TaskStopRequest{}, &interfaces.TaskStopResponse{})

	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool { calls, _, _ := renewer.state(); return calls > 0 }),
		wait.Timeout(5*time.Second),
		wait.Gap(20*time.Millisecond),
	))
	time.Sleep(300 * time.Millisecond)
	calls, _, _ := renewer.state()
	must.Eq(t, 1, calls)
}

// TestIdentityHook_Stop_EndsRenewal stops the hook right after starting a task
// whose renewable token expires on a whole second 1 to 2 seconds away, so its
// renewal falls due within a second. The renewer must never be called.
func TestIdentityHook_Stop_EndsRenewal(t *testing.T) {
	ci.Parallel(t)

	renewer := &fakeRenewer{t: t, ttl: time.Hour}
	exp := time.Now().Truncate(time.Second).Add(2 * time.Second)
	hook, _, _, _ := testStartedHook(t, structs.ChangeModeNoop, "", exp, renewer.renew)
	must.NoError(t, hook.Stop(context.Background(), &interfaces.TaskStopRequest{}, &interfaces.TaskStopResponse{}))

	time.Sleep(1500 * time.Millisecond)
	calls, _, _ := renewer.state()
	must.Eq(t, 0, calls)
}

// TestIdentityHook_Shutdown_EndsRenewal shuts the hook down, as a client
// shutdown that leaves the task running does, right after starting a task whose
// renewable token falls due within a second. The renewer must never be called.
func TestIdentityHook_Shutdown_EndsRenewal(t *testing.T) {
	ci.Parallel(t)

	renewer := &fakeRenewer{t: t, ttl: time.Hour}
	exp := time.Now().Truncate(time.Second).Add(2 * time.Second)
	hook, _, _, _ := testStartedHook(t, structs.ChangeModeNoop, "", exp, renewer.renew)
	sh, ok := any(hook).(interfaces.ShutdownHook)
	must.True(t, ok, must.Sprint("identity hook does not implement ShutdownHook"))
	sh.Shutdown()

	time.Sleep(1500 * time.Millisecond)
	calls, _, _ := renewer.state()
	must.Eq(t, 0, calls)
}
