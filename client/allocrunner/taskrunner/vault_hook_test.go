// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	vaultapi "github.com/hashicorp/vault/api"
	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocdir"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	"github.com/open-wander/wander/client/vaultclient"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	sconfig "github.com/open-wander/wander/nomad/structs/config"
)

// Statically assert the stats hook implements the expected interfaces
var _ interfaces.TaskPrestartHook = (*vaultHook)(nil)
var _ interfaces.TaskStopHook = (*vaultHook)(nil)
var _ interfaces.ShutdownHook = (*vaultHook)(nil)

// TestVaultHook_writeToken_ReplacesAtomically writes a Vault token, opens the
// secrets token file, and writes a second token. The open handle must still
// read the first token, because the new file replaces the old one instead of
// overwriting it in place.
func TestVaultHook_writeToken_ReplacesAtomically(t *testing.T) {
	ci.Parallel(t)

	h := &vaultHook{
		vaultBlock:          &structs.Vault{},
		privateDirTokenPath: filepath.Join(t.TempDir(), vaultTokenFile),
		secretsDirTokenPath: filepath.Join(t.TempDir(), vaultTokenFile),
	}
	must.NoError(t, h.writeToken("first-token"))

	open, err := os.Open(h.secretsDirTokenPath)
	must.NoError(t, err)
	defer open.Close()

	must.NoError(t, h.writeToken("second-token"))

	old, err := io.ReadAll(open)
	must.NoError(t, err)
	must.Eq(t, "first-token", string(old))

	current, err := os.ReadFile(h.secretsDirTokenPath)
	must.NoError(t, err)
	must.Eq(t, "second-token", string(current))
}

// TestVaultHook_writeToken_Modes writes a Vault token with and without the
// secrets file. Only the owner can read the private copy, only the owner can
// write the secrets copy, and disable_file leaves no secrets copy.
func TestVaultHook_writeToken_Modes(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name        string
		disableFile bool
	}{
		{name: "secrets file"},
		{name: "disable_file", disableFile: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &vaultHook{
				vaultBlock:          &structs.Vault{DisableFile: tc.disableFile},
				privateDirTokenPath: filepath.Join(t.TempDir(), vaultTokenFile),
				secretsDirTokenPath: filepath.Join(t.TempDir(), vaultTokenFile),
			}
			must.NoError(t, h.writeToken("token"))

			private, err := os.Stat(h.privateDirTokenPath)
			must.NoError(t, err)
			must.Eq(t, os.FileMode(0), private.Mode().Perm()&0o077, must.Sprintf("private token mode %v", private.Mode().Perm()))

			secrets, err := os.Stat(h.secretsDirTokenPath)
			if tc.disableFile {
				must.True(t, os.IsNotExist(err))
				return
			}
			must.NoError(t, err)
			must.Eq(t, os.FileMode(0), secrets.Mode().Perm()&0o022, must.Sprintf("secrets token mode %v", secrets.Mode().Perm()))
		})
	}
}

// -------------------------------------------------------------------------
// IDENTITY FLOW HELPERS
// -------------------------------------------------------------------------

// vaultTestTask records what the Vault hook does to its task: restarts,
// signals, kills, events and token updates. The hook calls it from its own
// goroutine, so every method takes the lock.
type vaultTestTask struct {
	mu       sync.Mutex
	restarts int
	signals  []string
	kills    []*structs.TaskEvent
	events   []*structs.TaskEvent
	tokens   []string
}

// Restart records a restart.
func (v *vaultTestTask) Restart(context.Context, *structs.TaskEvent, bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.restarts++
	return nil
}

// Signal records the signal name.
func (v *vaultTestTask) Signal(_ *structs.TaskEvent, signal string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.signals = append(v.signals, signal)
	return nil
}

// Kill records the kill event.
func (v *vaultTestTask) Kill(_ context.Context, event *structs.TaskEvent) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.kills = append(v.kills, event)
	return nil
}

// IsRunning reports the task as running.
func (v *vaultTestTask) IsRunning() bool {
	return true
}

// EmitEvent records the event.
func (v *vaultTestTask) EmitEvent(event *structs.TaskEvent) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.events = append(v.events, event)
}

// updatedVaultToken records the Vault token the hook hands to the task.
func (v *vaultTestTask) updatedVaultToken(token string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.tokens = append(v.tokens, token)
}

// state returns copies of the signals, kills, events and Vault tokens recorded
// so far.
func (v *vaultTestTask) state() (signals []string, kills, events []*structs.TaskEvent, tokens []string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.signals), slices.Clone(v.kills), slices.Clone(v.events), slices.Clone(v.tokens)
}

// vaultTestJWT holds the task's vault_default identity token as the identity
// hook publishes it. A test replaces it to stand in for a renewal.
type vaultTestJWT struct {
	mu    sync.Mutex
	token string
}

// set replaces the identity token.
func (j *vaultTestJWT) set(token string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.token = token
}

// get returns the token for the vault_default identity and nothing for any
// other name, so a hook that asks for the wrong identity never gets one.
func (j *vaultTestJWT) get(name string) string {
	if name != structs.VaultIdentityName(structs.VaultDefaultCluster) {
		return ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.token
}

// vaultTestLogin is one answer to a login: auth data or an error.
type vaultTestLogin struct {
	auth *vaultapi.SecretAuth
	err  error
}

// testVaultAuth returns the auth data of a Vault login that issued token with
// the given renewability and lease in seconds.
func testVaultAuth(token string, renewable bool, lease int) *vaultapi.SecretAuth {
	return &vaultapi.SecretAuth{ClientToken: token, Renewable: renewable, LeaseDuration: lease}
}

// testVaultLogins makes client answer logins with results in turn, repeating
// the last. It returns a function that reports the identity token and role
// each login sent.
func testVaultLogins(client *vaultclient.MockVaultClient, results ...vaultTestLogin) func() (jwts, roles []string) {
	var mu sync.Mutex
	var sentJWTs, sentRoles []string
	client.LoginWithJWTFn = func(_ context.Context, jwt, role string) (*vaultapi.SecretAuth, error) {
		mu.Lock()
		defer mu.Unlock()
		result := results[min(len(sentJWTs), len(results)-1)]
		sentJWTs = append(sentJWTs, jwt)
		sentRoles = append(sentRoles, role)
		return result.auth, result.err
	}
	return func() ([]string, []string) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sentJWTs), slices.Clone(sentRoles)
	}
}

// testVaultTaskDir returns a prestart request whose task private and secrets
// directories exist under a temporary directory.
func testVaultTaskDir(t *testing.T) *interfaces.TaskPrestartRequest {
	t.Helper()
	dir := t.TempDir()
	req := &interfaces.TaskPrestartRequest{TaskDir: &allocdir.TaskDir{
		PrivateDir: filepath.Join(dir, "private"),
		SecretsDir: filepath.Join(dir, "secrets"),
	}}
	must.NoError(t, os.MkdirAll(req.TaskDir.PrivateDir, 0o700))
	must.NoError(t, os.MkdirAll(req.TaskDir.SecretsDir, 0o700))
	return req
}

// testVaultIdentityHook builds a Vault hook on the identity flow that logs in
// with role and the vault_default token in jwt. It returns the hook, a
// prestart request for a new task directory, and the recording task.
func testVaultIdentityHook(t *testing.T, client vaultclient.VaultClient, vault *structs.Vault, role string, jwt *vaultTestJWT) (*vaultHook, *interfaces.TaskPrestartRequest, *vaultTestTask) {
	t.Helper()
	task := &vaultTestTask{}
	h := newVaultHook(&vaultHookConfig{
		vaultBlock:    vault,
		client:        client,
		events:        task,
		lifecycle:     task,
		updater:       task,
		logger:        testlog.HCLogger(t),
		alloc:         mock.Alloc(),
		task:          "web",
		identityName:  structs.VaultIdentityName(structs.VaultDefaultCluster),
		identityToken: jwt.get,
		role:          role,
	})
	t.Cleanup(h.Shutdown)
	return h, testVaultTaskDir(t), task
}

// testVaultPrestart runs the hook's prestart and fails the test if the hook has
// not handed the task a Vault token within ten seconds.
func testVaultPrestart(t *testing.T, h *vaultHook, req *interfaces.TaskPrestartRequest) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must.NoError(t, h.Prestart(ctx, req, &interfaces.TaskPrestartResponse{}))
	must.NoError(t, ctx.Err(), must.Sprint("prestart returned without a Vault token"))
}

// testVaultTokenFiles returns the Vault token in the task's private and
// secrets directories.
func testVaultTokenFiles(t *testing.T, req *interfaces.TaskPrestartRequest) (string, string) {
	t.Helper()
	private, err := os.ReadFile(filepath.Join(req.TaskDir.PrivateDir, vaultTokenFile))
	must.NoError(t, err)
	secrets, err := os.ReadFile(filepath.Join(req.TaskDir.SecretsDir, vaultTokenFile))
	must.NoError(t, err)
	return string(private), string(secrets)
}

// testWaitFor waits up to five seconds for cond to hold.
func testWaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(cond),
		wait.Timeout(5*time.Second),
		wait.Gap(10*time.Millisecond),
	))
}

// -------------------------------------------------------------------------
// IDENTITY FLOW
// -------------------------------------------------------------------------

// TestVaultHook_Identity_Login logs a task in with its vault_default token,
// with and without a role. The hook sends the token and the role as given,
// writes the Vault token to both token files, hands it to the task, renews it
// with an increment of 0, and never asks the servers to derive a token.
func TestVaultHook_Identity_Login(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		role string
	}{
		{name: "role", role: "workloads"},
		{name: "no role"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := vaultclient.NewMockVaultClient()
			client.DeriveTokenFn = func(*structs.Allocation, []string) (map[string]string, error) {
				t.Error("derived a Vault token on the identity flow")
				return nil, errors.New("not on the identity flow")
			}
			logins := testVaultLogins(client, vaultTestLogin{auth: testVaultAuth("vault-token", true, 60)})
			jwt := &vaultTestJWT{}
			jwt.set(testExpiringToken(t, time.Now().Add(time.Hour)))
			h, req, task := testVaultIdentityHook(t, client, &structs.Vault{}, tc.role, jwt)

			testVaultPrestart(t, h, req)

			jwts, roles := logins()
			must.Eq(t, []string{jwt.get(structs.VaultIdentityName(structs.VaultDefaultCluster))}, jwts)
			must.Eq(t, []string{tc.role}, roles)
			private, secrets := testVaultTokenFiles(t, req)
			must.Eq(t, "vault-token", private)
			must.Eq(t, "vault-token", secrets)
			_, _, _, tokens := task.state()
			must.Eq(t, []string{"vault-token"}, tokens)
			must.Eq(t, map[string]int{"vault-token": 0}, client.RenewTokenIncrements())
		})
	}
}

// TestVaultHook_Identity_Renewal logs in and gets a renewable token, a token
// that cannot be renewed such as a batch token, a token with no lease, and a
// renewable token for a task that sets allow_token_expiration. Only the first
// is renewed; the task gets its token every time.
func TestVaultHook_Identity_Renewal(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name            string
		auth            *vaultapi.SecretAuth
		allowExpiration bool
		renewed         bool
	}{
		{name: "renewable", auth: testVaultAuth("vault-token", true, 60), renewed: true},
		{name: "not renewable", auth: testVaultAuth("vault-token", false, 60)},
		{name: "no lease", auth: testVaultAuth("vault-token", true, 0)},
		{name: "allow_token_expiration", auth: testVaultAuth("vault-token", true, 60), allowExpiration: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := vaultclient.NewMockVaultClient()
			testVaultLogins(client, vaultTestLogin{auth: tc.auth})
			jwt := &vaultTestJWT{}
			jwt.set(testExpiringToken(t, time.Now().Add(time.Hour)))
			h, req, task := testVaultIdentityHook(t, client, &structs.Vault{AllowTokenExpiration: tc.allowExpiration}, "", jwt)

			testVaultPrestart(t, h, req)

			_, renewed := client.RenewTokenIncrements()["vault-token"]
			must.Eq(t, tc.renewed, renewed)
			_, _, _, tokens := task.state()
			must.Eq(t, []string{"vault-token"}, tokens)
		})
	}
}

// TestVaultHook_Identity_WaitsForToken starts the hook while the task's
// vault_default token has expired. The hook tells the task it is waiting, does
// not log in with the expired token, and logs in once a fresh token arrives.
func TestVaultHook_Identity_WaitsForToken(t *testing.T) {
	ci.Parallel(t)

	client := vaultclient.NewMockVaultClient()
	logins := testVaultLogins(client, vaultTestLogin{auth: testVaultAuth("vault-token", true, 60)})
	jwt := &vaultTestJWT{}
	jwt.set(testExpiringToken(t, time.Now().Add(-time.Minute)))
	h, req, task := testVaultIdentityHook(t, client, &structs.Vault{}, "", jwt)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- h.Prestart(ctx, req, &interfaces.TaskPrestartResponse{}) }()

	testWaitFor(t, func() bool {
		_, _, events, _ := task.state()
		return len(events) > 0
	})
	_, _, events, _ := task.state()
	must.Eq(t, structs.TaskHookMessage, events[0].Type)
	must.StrContains(t, events[0].DisplayMessage, "waiting")
	jwts, _ := logins()
	must.SliceEmpty(t, jwts)

	fresh := testExpiringToken(t, time.Now().Add(time.Hour))
	jwt.set(fresh)
	must.NoError(t, <-errCh)
	must.NoError(t, ctx.Err())
	jwts, _ = logins()
	must.Eq(t, []string{fresh}, jwts)
}

// TestVaultHook_Identity_LoginRefused logs in while Vault refuses the login.
// The hook kills the task as failed and does not try again.
func TestVaultHook_Identity_LoginRefused(t *testing.T) {
	ci.Parallel(t)

	client := vaultclient.NewMockVaultClient()
	logins := testVaultLogins(client, vaultTestLogin{err: errors.New("Vault login at auth/jwt-nomad failed: invalid audience (aud) claim")})
	jwt := &vaultTestJWT{}
	jwt.set(testExpiringToken(t, time.Now().Add(time.Hour)))
	h, req, task := testVaultIdentityHook(t, client, &structs.Vault{}, "", jwt)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = h.Prestart(ctx, req, &interfaces.TaskPrestartResponse{}) }()

	testWaitFor(t, func() bool {
		_, kills, _, _ := task.state()
		return len(kills) > 0
	})
	_, kills, _, tokens := task.state()
	must.True(t, kills[0].FailsTask)
	must.StrContains(t, kills[0].DisplayMessage, "invalid audience")
	must.SliceEmpty(t, tokens)
	jwts, _ := logins()
	must.Len(t, 1, jwts)
}

// TestVaultHook_Identity_LoginRetried logs in while Vault is unavailable for
// the first attempt. The hook waits and tries again, and the task gets the
// token from the second login without being killed.
func TestVaultHook_Identity_LoginRetried(t *testing.T) {
	ci.Parallel(t)

	client := vaultclient.NewMockVaultClient()
	logins := testVaultLogins(client,
		vaultTestLogin{err: structs.NewRecoverableError(errors.New("connection refused"), true)},
		vaultTestLogin{auth: testVaultAuth("vault-token", true, 60)},
	)
	jwt := &vaultTestJWT{}
	jwt.set(testExpiringToken(t, time.Now().Add(time.Hour)))
	h, req, task := testVaultIdentityHook(t, client, &structs.Vault{}, "", jwt)

	testVaultPrestart(t, h, req)

	_, kills, _, tokens := task.state()
	must.SliceEmpty(t, kills)
	must.Eq(t, []string{"vault-token"}, tokens)
	jwts, _ := logins()
	must.Len(t, 2, jwts)
}

// TestVaultHook_Identity_RenewalFailure fails the renewal of a task's Vault
// token after the identity hook has replaced its vault_default token. The hook
// stops renewing the old token, logs in again with the new identity token,
// writes and renews the new Vault token, signals the task as its change_mode
// asks, and hands it the new token.
func TestVaultHook_Identity_RenewalFailure(t *testing.T) {
	ci.Parallel(t)

	client := vaultclient.NewMockVaultClient()
	logins := testVaultLogins(client,
		vaultTestLogin{auth: testVaultAuth("token-1", true, 60)},
		vaultTestLogin{auth: testVaultAuth("token-2", true, 60)},
	)
	first := testExpiringToken(t, time.Now().Add(time.Hour))
	jwt := &vaultTestJWT{}
	jwt.set(first)
	vault := &structs.Vault{ChangeMode: structs.VaultChangeModeSignal, ChangeSignal: "SIGHUP"}
	h, req, task := testVaultIdentityHook(t, client, vault, "workloads", jwt)
	testVaultPrestart(t, h, req)

	second := testExpiringToken(t, time.Now().Add(2*time.Hour))
	jwt.set(second)
	client.RenewTokens()["token-1"] <- errors.New("permission denied")

	testWaitFor(t, func() bool {
		_, _, _, tokens := task.state()
		return len(tokens) == 2
	})
	jwts, roles := logins()
	must.Eq(t, []string{first, second}, jwts)
	must.Eq(t, []string{"workloads", "workloads"}, roles)
	signals, kills, _, tokens := task.state()
	must.Eq(t, []string{"token-1", "token-2"}, tokens)
	must.Eq(t, []string{"SIGHUP"}, signals)
	must.SliceEmpty(t, kills)
	private, secrets := testVaultTokenFiles(t, req)
	must.Eq(t, "token-2", private)
	must.Eq(t, "token-2", secrets)
	must.MapContainsKey(t, client.RenewTokenIncrements(), "token-2")
	must.SliceContains(t, client.StoppedTokens(), "token-1")
}

// TestVaultHook_Identity_Restore restarts the hook with a Vault token on disk
// that Vault reports as renewable, as a batch token that cannot be renewed,
// and as unknown. The hook keeps a token Vault knows, renewing it only when it
// can be renewed, and logs in again in place of an unknown one.
func TestVaultHook_Identity_Restore(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name      string
		lookup    map[string]any
		lookupErr error
		want      string
		renewed   bool
		logins    int
	}{
		{
			name:    "renewable",
			lookup:  map[string]any{"renewable": true, "ttl": 60, "type": "service"},
			want:    "recovered",
			renewed: true,
		},
		{
			name:   "batch",
			lookup: map[string]any{"renewable": false, "ttl": 60, "type": "batch"},
			want:   "recovered",
		},
		{
			name:      "unknown",
			lookupErr: errors.New("permission denied"),
			want:      "new-token",
			renewed:   true,
			logins:    1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := vaultclient.NewMockVaultClient()
			client.LookupSelfFn = func(token string) (*vaultapi.Secret, error) {
				if token != "recovered" || tc.lookupErr != nil {
					return nil, tc.lookupErr
				}
				return &vaultapi.Secret{Data: tc.lookup}, nil
			}
			logins := testVaultLogins(client, vaultTestLogin{auth: testVaultAuth("new-token", true, 60)})
			jwt := &vaultTestJWT{}
			jwt.set(testExpiringToken(t, time.Now().Add(time.Hour)))
			h, req, task := testVaultIdentityHook(t, client, &structs.Vault{}, "", jwt)
			must.NoError(t, os.WriteFile(filepath.Join(req.TaskDir.PrivateDir, vaultTokenFile), []byte("recovered"), 0o600))

			testVaultPrestart(t, h, req)

			_, _, _, tokens := task.state()
			must.Eq(t, []string{tc.want}, tokens)
			_, renewed := client.RenewTokenIncrements()[tc.want]
			must.Eq(t, tc.renewed, renewed)
			jwts, _ := logins()
			must.Len(t, tc.logins, jwts)
			private, err := os.ReadFile(filepath.Join(req.TaskDir.PrivateDir, vaultTokenFile))
			must.NoError(t, err)
			must.Eq(t, tc.want, string(private))
		})
	}
}

// -------------------------------------------------------------------------
// LEGACY FLOW
// -------------------------------------------------------------------------

// TestVaultHook_RenewStartFailure_BacksOff restores a Vault token whose
// renewal cannot start, then derives a new one whose renewal cannot start
// either. The hook derives straight after the restored token fails, then waits
// before deriving again instead of asking the servers in a tight loop.
func TestVaultHook_RenewStartFailure_BacksOff(t *testing.T) {
	ci.Parallel(t)

	client := vaultclient.NewMockVaultClient()
	var mu sync.Mutex
	derives := 0
	client.DeriveTokenFn = func(*structs.Allocation, []string) (map[string]string, error) {
		mu.Lock()
		defer mu.Unlock()
		derives++
		return map[string]string{"web": "fresh"}, nil
	}
	countDerives := func() int {
		mu.Lock()
		defer mu.Unlock()
		return derives
	}
	client.SetRenewTokenError("recovered", errors.New("token not found"))
	client.SetRenewTokenError("fresh", errors.New("token not found"))

	task := &vaultTestTask{}
	h := newVaultHook(&vaultHookConfig{
		vaultBlock: &structs.Vault{},
		client:     client,
		events:     task,
		lifecycle:  task,
		updater:    task,
		logger:     testlog.HCLogger(t),
		alloc:      mock.Alloc(),
		task:       "web",
	})
	t.Cleanup(h.Shutdown)
	req := testVaultTaskDir(t)
	must.NoError(t, os.WriteFile(filepath.Join(req.TaskDir.PrivateDir, vaultTokenFile), []byte("recovered"), 0o600))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = h.Prestart(ctx, req, &interfaces.TaskPrestartResponse{}) }()

	testWaitFor(t, func() bool { return countDerives() >= 1 })
	time.Sleep(time.Second)
	must.Eq(t, 1, countDerives())
}

// -------------------------------------------------------------------------
// LOGIN ROLE
// -------------------------------------------------------------------------

// TestVaultLoginRole picks the login role for a task whose vault block sets a
// role, for one that does not on a client with create_from_role, and for one
// with neither. The task's role wins, the client's is the fallback, and with
// neither the role is empty so Vault uses its default role.
func TestVaultLoginRole(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name       string
		taskRole   string
		clientRole string
		want       string
	}{
		{name: "task role", taskRole: "task-role", clientRole: "client-role", want: "task-role"},
		{name: "client role", clientRole: "client-role", want: "client-role"},
		{name: "no role"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := vaultLoginRole(&structs.Vault{Role: tc.taskRole}, &sconfig.VaultConfig{Role: tc.clientRole})
			must.Eq(t, tc.want, got)
		})
	}
	must.Eq(t, "task-role", vaultLoginRole(&structs.Vault{Role: "task-role"}, nil))
}
