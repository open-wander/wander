// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shoenig/test/must"
	"github.com/shoenig/test/wait"

	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs/config"
)

func TestManager_NoControllers(t *testing.T) {
	ci.Parallel(t)

	m, err := NewManager(ManagerConfig{Logger: testLogger(t)})
	must.NoError(t, err)

	must.False(t, m.Enabled())
	must.NoError(t, m.Start())
	must.SliceEmpty(t, m.Controllers())
	must.Eq(t, "", m.GossipFingerprint())
	m.Shutdown()
}

func TestManager_NilIsSafe(t *testing.T) {
	ci.Parallel(t)

	var m *Manager
	must.False(t, m.Enabled())
	must.Nil(t, m.Controllers())
	must.Eq(t, "", m.Fingerprint())
	must.Eq(t, "", m.PublishedFingerprint())
	must.Eq(t, "", m.GossipFingerprint())
	m.Shutdown()
}

func TestManager_NeedsADataDir(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	cfg := testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}))

	_, err := NewManager(ManagerConfig{Logger: testLogger(t), Admission: cfg})
	must.ErrorContains(t, err, "data_dir")
}

func TestManager_StartAndCall(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	spec := testPluginSpec{
		Name:       "test-controller",
		Version:    "1.2.3",
		Operations: []string{admission.OperationRegister},
		Patch:      `[{"op":"replace","path":"/Priority","value":99}]`,
		Warnings:   []string{"a warning"},
		Violations: []testViolation{{Code: "denied", Message: "no"}},
	}
	m := testManager(t, testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, spec)))

	must.True(t, m.Enabled())
	must.NoError(t, m.Start())
	must.NotEq(t, "", m.Fingerprint())
	must.Eq(t, 16, len(m.GossipFingerprint()))
	// What leaves the server is the published digest, not the one that covers
	// the values in env.
	must.NotEq(t, m.Fingerprint(), m.PublishedFingerprint())
	must.StrHasPrefix(t, m.GossipFingerprint(), m.PublishedFingerprint())

	controllers := m.Controllers()
	must.Len(t, 1, controllers)
	c := controllers[0]
	must.Eq(t, "one", c.Name())

	running, err := c.Running()
	must.True(t, running)
	must.NoError(t, err)

	described := c.Describe()
	must.NotNil(t, described)
	must.Eq(t, "test-controller", described.GetName())
	must.Eq(t, "1.2.3", described.GetVersion())
	must.Eq(t, []uint32{admission.ProtocolVersion1}, described.GetProtocolVersions())
	must.SliceContainsAll(t, admission.Roles, described.GetRoles())
	must.Eq(t, []string{admission.OperationRegister}, described.GetOperations())

	// It asked for register only, so it is not called for the others.
	must.True(t, c.Wants(admission.RoleMutate, admission.OperationRegister, admission.ObjectKindJob))
	must.False(t, c.Wants(admission.RoleMutate, admission.OperationScale, admission.ObjectKindJob))
	must.False(t, c.Wants(admission.RoleMutate, admission.OperationRegister, "node"))

	mutated, err := c.Mutate(context.Background(), &proto.MutateRequest{})
	must.NoError(t, err)
	must.Eq(t, spec.Patch, string(mutated.GetPatch()))
	must.Eq(t, []string{"a warning"}, mutated.GetWarnings())

	validated, err := c.Validate(context.Background(), &proto.ValidateRequest{})
	must.NoError(t, err)
	must.Len(t, 1, validated.GetViolations())
	must.Eq(t, "denied", validated.GetViolations()[0].GetCode())
}

func TestManager_StartRefusesABadController(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		spec testPluginSpec
		edit func(*config.AdmissionControllerConfig)
		want string
	}{
		{
			name: "checksum mismatch",
			edit: func(c *config.AdmissionControllerConfig) { c.SHA256 = strings.Repeat("ab", 32) },
			want: "does not match its configured sha256",
		},
		{
			name: "no protocol version in common",
			spec: testPluginSpec{ProtocolVersions: []uint32{7, 9}},
			want: "this server speaks",
		},
		{
			name: "no role this server knows",
			spec: testPluginSpec{Roles: []string{"transmogrify"}},
			want: "none of which this server knows",
		},
		{
			name: "no operation this server knows",
			spec: testPluginSpec{Operations: []string{"teleport"}},
			want: "none of which this server knows",
		},
		{
			name: "describe fails",
			spec: testPluginSpec{FailDescribe: true},
			want: "did not answer Describe",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			pluginDir, sum := testPluginDir(t, "controller")
			ccfg := testControllerConfig(t, "one", "controller", sum, tc.spec)
			if tc.edit != nil {
				tc.edit(ccfg)
			}

			m := testManager(t, testAdmissionConfig(t, pluginDir, ccfg))
			err := m.Start()
			must.ErrorContains(t, err, tc.want)
			must.SliceEmpty(t, m.Controllers())
		})
	}
}

// TestManager_StartRefusesSomethingThatIsNotAController covers a binary that
// is not a controller at all: the handshake never completes and the server
// does not come up.
func TestManager_StartRefusesSomethingThatIsNotAController(t *testing.T) {
	ci.Parallel(t)

	pluginDir := t.TempDir()
	path := filepath.Join(pluginDir, "controller")
	must.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755))

	ccfg := testControllerConfig(t, "one", "controller", checksumOf(t, path), testPluginSpec{})
	ccfg.StartupTimeout = 10 * time.Second

	m := testManager(t, testAdmissionConfig(t, pluginDir, ccfg))
	must.ErrorContains(t, m.Start(), `admission controller "one"`)
	must.SliceEmpty(t, m.Controllers())
}

func TestManager_StartLeavesNothingRunningOnFailure(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "good", "bad")
	good := testControllerConfig(t, "good", "good", sum, testPluginSpec{})
	bad := testControllerConfig(t, "bad", "bad", strings.Repeat("cd", 32), testPluginSpec{})

	m := testManager(t, testAdmissionConfig(t, pluginDir, good, bad))
	must.ErrorContains(t, m.Start(), `admission controller "bad"`)
	must.SliceEmpty(t, m.Controllers())

	// Nothing is left in the runtime directory for a later start to pick up.
	entries, err := os.ReadDir(filepath.Join(m.runtimeDir))
	if err == nil {
		must.SliceEmpty(t, entries)
	}
}

// TestManager_EnvironmentIsNotInherited is the point of launching the plugin
// ourselves: the server's own environment holds a Vault token, cloud
// credentials and the operator's Wander token, and a controller is
// third-party code.
func TestManager_EnvironmentIsNotInherited(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	spec := testPluginSpec{EchoEnv: true}
	ccfg := testControllerConfig(t, "one", "controller", sum, spec)
	ccfg.Env["CONTROLLER_SETTING"] = "visible"

	m := testManager(t, testAdmissionConfig(t, pluginDir, ccfg))
	must.NoError(t, m.Start())

	env := environmentOf(t, m.Controllers()[0])
	must.SliceContains(t, env, "CONTROLLER_SETTING=visible")

	for _, entry := range env {
		must.False(t, strings.HasPrefix(entry, envTestPluginLeak+"="),
			must.Sprintf("the server's own environment reached the controller: %s", entry))
	}
	// The handshake has to be there or the plugin would not have started, and
	// nothing else from the server's environment is.
	must.True(t, slices.ContainsFunc(env, func(entry string) bool {
		return strings.HasPrefix(entry, admission.Handshake.MagicCookieKey+"=")
	}))
	must.False(t, slices.ContainsFunc(env, func(entry string) bool {
		return strings.HasPrefix(entry, "HOME=") || strings.HasPrefix(entry, "PATH=")
	}), must.Sprint("the server's own environment reached the controller"))
}

func TestManager_RestartsACrashedPlugin(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "one", "controller", sum, testPluginSpec{ExitAfterMS: 300})

	m := testManager(t, testAdmissionConfig(t, pluginDir, ccfg))
	must.NoError(t, m.Start())
	c := m.Controllers()[0]

	// It kills itself, so the supervisor sees it go and starts it again. The
	// replacement kills itself too, which is what the backoff is for; one
	// restart is enough to show the loop works.
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool {
			running, _ := c.Running()
			return !running
		}),
		wait.Timeout(10*time.Second),
		wait.Gap(20*time.Millisecond),
	))
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool {
			running, _ := c.Running()
			return running
		}),
		wait.Timeout(30*time.Second),
		wait.Gap(50*time.Millisecond),
	))
}

// TestManager_ARestartRehashesTheBinary covers the swap an operator did not
// mean to make: the file under plugin_dir changed, so the controller the
// configuration describes is no longer on disk and nothing is started.
func TestManager_ARestartRehashesTheBinary(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "one", "controller", sum, testPluginSpec{ExitAfterMS: 300})

	m := testManager(t, testAdmissionConfig(t, pluginDir, ccfg))
	must.NoError(t, m.Start())
	c := m.Controllers()[0]

	must.NoError(t, os.WriteFile(filepath.Join(pluginDir, "controller"),
		[]byte("#!/bin/sh\nexit 0\n"), 0o755))

	must.Wait(t, wait.InitialSuccess(
		wait.ErrorFunc(func() error {
			_, err := c.Mutate(context.Background(), &proto.MutateRequest{})
			if err == nil {
				return errors.New("the controller is still running")
			}
			if !errors.Is(err, ErrNotRunning) {
				return fmt.Errorf("unexpected error: %w", err)
			}
			if !strings.Contains(err.Error(), "does not match its configured sha256") {
				return fmt.Errorf("the checksum was not the reason: %w", err)
			}
			return nil
		}),
		wait.Timeout(30*time.Second),
		wait.Gap(100*time.Millisecond),
	))
}

func TestManager_ConcurrentCalls(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "one", "controller", sum, testPluginSpec{
		MutateDelayMS: 20,
		Patch:         `[]`,
	})

	m := testManager(t, testAdmissionConfig(t, pluginDir, ccfg))
	must.NoError(t, m.Start())
	c := m.Controllers()[0]

	var wg sync.WaitGroup
	errs := make([]error, 32)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = c.Mutate(context.Background(), &proto.MutateRequest{
				Admission: &proto.AdmissionRequest{RequestId: fmt.Sprintf("r%d", i)},
			})
		}()
	}
	wg.Wait()
	for i, err := range errs {
		must.NoError(t, err, must.Sprintf("call %d", i))
	}
}

func TestManager_CallTimeout(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "one", "controller", sum, testPluginSpec{MutateDelayMS: 2000})
	ccfg.Timeout = 100 * time.Millisecond

	m := testManager(t, testAdmissionConfig(t, pluginDir, ccfg))
	must.NoError(t, m.Start())

	_, err := m.Controllers()[0].Mutate(context.Background(), &proto.MutateRequest{})
	must.ErrorContains(t, err, "DeadlineExceeded")
}

func TestManager_ReloadInPlace(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "one", "controller", sum, testPluginSpec{})

	cfg := testAdmissionConfig(t, pluginDir, ccfg)
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	before := m.Controllers()[0]
	pidBefore := before.pid()

	next := cfg.Copy()
	next.Controllers[0].Timeout = 7 * time.Second
	next.Controllers[0].FailurePolicy = config.AdmissionFailurePolicyIgnore
	next.Controllers[0].SkipNamespaces = []string{"dev"}
	next.Controllers[0].MaxMessageSize = 1024 * 1024
	must.NoError(t, m.Reload(next))

	after := m.Controllers()[0]
	must.Eq(t, before, after, must.Sprint("the controller was replaced"))
	must.Eq(t, pidBefore, after.pid(), must.Sprint("the plugin was restarted"))
	must.Eq(t, 7*time.Second, after.Config().Timeout)
	must.Eq(t, config.AdmissionFailurePolicyIgnore, after.FailurePolicy())
	must.True(t, after.SkipsNamespace("dev"))
}

func TestManager_ReloadRestarts(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "one", "controller", sum, testPluginSpec{Version: "1"})

	cfg := testAdmissionConfig(t, pluginDir, ccfg)
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	c := m.Controllers()[0]
	pidBefore := c.pid()
	must.Eq(t, "1", c.Describe().GetVersion())

	next := cfg.Copy()
	next.Controllers[0].Env = testPluginSpec{Version: "2"}.env()
	must.NoError(t, m.Reload(next))

	must.Eq(t, c, m.Controllers()[0], must.Sprint("the controller was replaced"))
	must.NotEq(t, pidBefore, c.pid(), must.Sprint("the plugin was not restarted"))
	must.Eq(t, "2", c.Describe().GetVersion())
}

func TestManager_ReloadFailureChangesNothing(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	ccfg := testControllerConfig(t, "one", "controller", sum, testPluginSpec{Version: "1"})

	cfg := testAdmissionConfig(t, pluginDir, ccfg)
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	c := m.Controllers()[0]
	pidBefore := c.pid()

	next := cfg.Copy()
	next.Controllers[0].SHA256 = strings.Repeat("ef", 32)
	next.Controllers = append(next.Controllers,
		testControllerConfig(t, "two", "controller", sum, testPluginSpec{}))
	must.ErrorContains(t, m.Reload(next), "sha256")

	must.Len(t, 1, m.Controllers())
	must.Eq(t, c, m.Controllers()[0])
	must.Eq(t, pidBefore, c.pid())
	must.Eq(t, sum, c.Config().SHA256)

	_, err := c.Mutate(context.Background(), &proto.MutateRequest{})
	must.NoError(t, err)
}

// TestManager_ReloadFailureKeepsTheSettingsOfTheOthers covers the settings that
// take effect per call rather than per process. They are applied without
// restarting anything, which must still not happen until the whole
// configuration has been accepted: a controller that answered by the timeout
// and the failure policy of a rejected reload would be enforcing rules no
// server was told to enforce, and the fingerprint its peers compare would say
// otherwise.
func TestManager_ReloadFailureKeepsTheSettingsOfTheOthers(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	cfg := testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}))
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	c := m.Controllers()[0]
	before := c.Config().Timeout

	// The first controller only changes what takes effect per call; the second
	// cannot start at all.
	next := cfg.Copy()
	next.Controllers[0].Timeout = 7 * time.Second
	next.Controllers[0].FailurePolicy = config.AdmissionFailurePolicyIgnore
	next.Controllers[0].SkipNamespaces = []string{"dev"}
	broken := testControllerConfig(t, "two", "controller", sum, testPluginSpec{})
	broken.SHA256 = strings.Repeat("ef", 32)
	next.Controllers = append(next.Controllers, broken)

	must.ErrorContains(t, m.Reload(next), "sha256")

	must.Len(t, 1, m.Controllers())
	must.Eq(t, before, c.Config().Timeout)
	must.Eq(t, config.AdmissionFailurePolicyFail, c.FailurePolicy())
	must.False(t, c.SkipsNamespace("dev"))
	must.Eq(t, cfg.Fingerprint(), m.Fingerprint())
}

// TestManager_ReloadOfTheSameConfigurationDoesNothing covers the reload every
// SIGHUP for something else is: the configuration the server is already
// running. It must not restage a binary or disturb a running plugin.
func TestManager_ReloadOfTheSameConfigurationDoesNothing(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	cfg := testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}))
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	c := m.Controllers()[0]
	pidBefore := c.pid()

	must.NoError(t, m.Reload(cfg.Copy()))

	must.Eq(t, c, m.Controllers()[0])
	must.Eq(t, pidBefore, c.pid())
	must.Eq(t, cfg.Fingerprint(), m.Fingerprint())
}

func TestManager_ReloadRefusesAnInvalidConfiguration(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	cfg := testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}))
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	next := cfg.Copy()
	next.Controllers[0].SHA256 = ""
	must.ErrorContains(t, m.Reload(next), "sha256 is required")
	must.Len(t, 1, m.Controllers())
}

func TestManager_ReloadAddsAndRemoves(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	cfg := testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}))
	m := testManager(t, cfg)
	must.NoError(t, m.Start())
	one := m.Controllers()[0]

	next := cfg.Copy()
	next.Controllers = []*config.AdmissionControllerConfig{
		testControllerConfig(t, "two", "controller", sum, testPluginSpec{}),
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}),
	}
	must.NoError(t, m.Reload(next))

	// The order the blocks appear in is the order the pipeline calls them in.
	controllers := m.Controllers()
	must.Len(t, 2, controllers)
	must.Eq(t, "two", controllers[0].Name())
	must.Eq(t, "one", controllers[1].Name())
	must.Eq(t, one, controllers[1], must.Sprint("the kept controller was replaced"))

	next2 := next.Copy()
	next2.Controllers = nil
	must.NoError(t, m.Reload(next2))
	must.SliceEmpty(t, m.Controllers())
	must.False(t, m.Enabled())

	// The one that was dropped stops serving.
	must.Wait(t, wait.InitialSuccess(
		wait.BoolFunc(func() bool {
			running, _ := one.Running()
			return !running
		}),
		wait.Timeout(10*time.Second),
		wait.Gap(20*time.Millisecond),
	))
}

func TestManager_ShutdownClearsTheRuntimeDirectory(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	m := testManager(t, testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{})))
	must.NoError(t, m.Start())

	entries, err := os.ReadDir(m.runtimeDir)
	must.NoError(t, err)
	must.Len(t, 1, entries)

	m.Shutdown()

	entries, err = os.ReadDir(m.runtimeDir)
	must.NoError(t, err)
	must.SliceEmpty(t, entries)
	must.SliceEmpty(t, m.Controllers())
}

func checksumOf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must.NoError(t, err)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// TestManager_ReloadFromNone covers a server started with no admission block at
// all: the operator adds one and reloads, and the controllers come up without
// a restart of the server.
func TestManager_ReloadFromNone(t *testing.T) {
	ci.Parallel(t)

	m := testManager(t, config.DefaultAdmissionConfig())
	must.NoError(t, m.Start())
	must.False(t, m.Enabled())

	pluginDir, sum := testPluginDir(t, "controller")
	next := testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{Version: "9"}))
	must.NoError(t, m.Reload(next))

	must.True(t, m.Enabled())
	must.Len(t, 1, m.Controllers())
	must.Eq(t, "9", m.Controllers()[0].Describe().GetVersion())
}

// TestManager_ReloadMovesThePluginDirectory covers a plugin_dir that changed
// without anything else: the binary is somewhere else now, so the controller
// is started again from the new location.
func TestManager_ReloadMovesThePluginDirectory(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	cfg := testAdmissionConfig(t, pluginDir,
		testControllerConfig(t, "one", "controller", sum, testPluginSpec{}))
	m := testManager(t, cfg)
	must.NoError(t, m.Start())

	c := m.Controllers()[0]
	pidBefore := c.pid()

	movedDir, movedSum := testPluginDir(t, "controller")
	next := cfg.Copy()
	next.PluginDir = movedDir
	next.Controllers[0].SHA256 = movedSum
	must.NoError(t, m.Reload(next))

	must.NotEq(t, pidBefore, c.pid())
	must.Eq(t, movedDir, c.currentPluginDir())
}
