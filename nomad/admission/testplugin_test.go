// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	"github.com/open-wander/wander/helper/users"
	"github.com/open-wander/wander/nomad/structs/config"
)

// The tests in this package need a real controller binary, because the whole
// point of the runtime is what happens to a separate process: its checksum,
// its environment, its user and its restarts. Rather than build one, the test
// binary serves as the controller: it re-executes itself and, seeing the spec
// in its environment, runs as a plugin instead of running tests.
const envTestPluginSpec = "WANDER_TEST_ADMISSION_PLUGIN_SPEC"

// envTestPluginLeak is set in the test process's own environment and must
// never be seen by a controller.
const envTestPluginLeak = "WANDER_TEST_ADMISSION_SHOULD_NOT_LEAK"

func TestMain(m *testing.M) {
	if spec := os.Getenv(envTestPluginSpec); spec != "" {
		runTestPlugin(spec)
		return
	}
	os.Setenv(envTestPluginLeak, "a secret the controller must not see")
	os.Exit(m.Run())
}

// testPluginSpec is how a test tells the controller what to be. It travels in
// the controller's configured environment, which is also how the tests check
// that the environment arrives and that nothing else does.
type testPluginSpec struct {
	Name             string          `json:"name,omitempty"`
	Version          string          `json:"version,omitempty"`
	ProtocolVersions []uint32        `json:"protocol_versions,omitempty"`
	Roles            []string        `json:"roles,omitempty"`
	Operations       []string        `json:"operations,omitempty"`
	ObjectKinds      []string        `json:"object_kinds,omitempty"`
	Patch            string          `json:"patch,omitempty"`
	Warnings         []string        `json:"warnings,omitempty"`
	Violations       []testViolation `json:"violations,omitempty"`
	FailDescribe     bool            `json:"fail_describe,omitempty"`
	EchoEnv          bool            `json:"echo_env,omitempty"`
	MutateDelayMS    int             `json:"mutate_delay_ms,omitempty"`
	ExitAfterMS      int             `json:"exit_after_ms,omitempty"`
	Stderr           string          `json:"stderr,omitempty"`
	StderrRepeat     int             `json:"stderr_repeat,omitempty"`
}

type testViolation struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (s testPluginSpec) env() map[string]string {
	encoded, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return map[string]string{envTestPluginSpec: string(encoded)}
}

// runTestPlugin is the controller's main function.
func runTestPlugin(encoded string) {
	var spec testPluginSpec
	if err := json.Unmarshal([]byte(encoded), &spec); err != nil {
		fmt.Fprintf(os.Stderr, "bad spec: %v\n", err)
		os.Exit(2)
	}

	for i := 0; i < spec.StderrRepeat; i++ {
		fmt.Fprintln(os.Stderr, spec.Stderr)
	}
	if spec.ExitAfterMS > 0 {
		go func() {
			time.Sleep(time.Duration(spec.ExitAfterMS) * time.Millisecond)
			os.Exit(3)
		}()
	}

	admission.Serve(&testPluginServer{spec: spec}, hclog.New(&hclog.LoggerOptions{
		Output: os.Stderr,
		Level:  hclog.Error,
	}))
}

type testPluginServer struct {
	proto.UnimplementedAdmissionServiceServer
	spec testPluginSpec
}

func (p *testPluginServer) Describe(_ context.Context, _ *proto.DescribeRequest) (*proto.DescribeResponse, error) {
	if p.spec.FailDescribe {
		return nil, fmt.Errorf("the controller refuses to describe itself")
	}
	versions := p.spec.ProtocolVersions
	if len(versions) == 0 {
		versions = []uint32{admission.ProtocolVersion1}
	}
	roles := p.spec.Roles
	if len(roles) == 0 {
		roles = admission.Roles
	}
	return &proto.DescribeResponse{
		Name:             p.spec.Name,
		Version:          p.spec.Version,
		ProtocolVersions: versions,
		Roles:            roles,
		Operations:       p.spec.Operations,
		ObjectKinds:      p.spec.ObjectKinds,
	}, nil
}

func (p *testPluginServer) Mutate(_ context.Context, _ *proto.MutateRequest) (*proto.MutateResponse, error) {
	if p.spec.MutateDelayMS > 0 {
		time.Sleep(time.Duration(p.spec.MutateDelayMS) * time.Millisecond)
	}
	warnings := p.spec.Warnings
	if p.spec.EchoEnv {
		warnings = append(append([]string{}, warnings...), os.Environ()...)
	}
	return &proto.MutateResponse{
		Patch:    []byte(p.spec.Patch),
		Warnings: warnings,
	}, nil
}

func (p *testPluginServer) Validate(_ context.Context, _ *proto.ValidateRequest) (*proto.ValidateResponse, error) {
	violations := make([]*proto.Violation, 0, len(p.spec.Violations))
	for _, v := range p.spec.Violations {
		violations = append(violations, &proto.Violation{Code: v.Code, Message: v.Message})
	}
	return &proto.ValidateResponse{Violations: violations, Warnings: p.spec.Warnings}, nil
}

// testPluginDir makes a directory holding a copy of the test binary under the
// given name, and returns the directory and the copy's checksum. A hard link
// would do, but a copy keeps each test free to replace its own binary.
func testPluginDir(t *testing.T, names ...string) (string, string) {
	t.Helper()

	dir := t.TempDir()
	var sum string
	for _, name := range names {
		sum = copyTestBinary(t, filepath.Join(dir, name))
	}
	return dir, sum
}

func copyTestBinary(t *testing.T, path string) string {
	t.Helper()

	self, err := os.Executable()
	must.NoError(t, err)

	src, err := os.Open(self)
	must.NoError(t, err)
	defer src.Close()

	// Written as 0755 rather than 0555 so that a test can replace it.
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	must.NoError(t, err)
	defer dst.Close()

	digest := sha256.New()
	_, err = io.Copy(io.MultiWriter(dst, digest), src)
	must.NoError(t, err)
	must.NoError(t, dst.Sync())

	return hex.EncodeToString(digest.Sum(nil))
}

// testControllerConfig is a canonicalised controller block pointing at the
// copied test binary.
func testControllerConfig(t *testing.T, name, plugin, sum string, spec testPluginSpec) *config.AdmissionControllerConfig {
	t.Helper()

	return &config.AdmissionControllerConfig{
		Name:           name,
		Plugin:         plugin,
		SHA256:         sum,
		User:           testPluginUser(t),
		Env:            spec.env(),
		Timeout:        5 * time.Second,
		StartupTimeout: 30 * time.Second,
		FailurePolicy:  config.AdmissionFailurePolicyFail,
		MaxMessageSize: config.DefaultAdmissionMaxMessageSize,
	}
}

// testPluginUser is the user the test controllers run as. A controller never
// runs as root, so a test process that is root has to name a user for every
// controller it configures, and CI runs this package under sudo. Left empty
// otherwise, so that off CI a controller runs as the test process does, which
// is how a server runs one.
//
// The account that invoked sudo is preferred because it certainly exists and
// owns nothing the controller should not reach; nobody is the fallback for a
// root shell that was not reached through sudo.
func testPluginUser(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		return ""
	}

	for _, candidate := range []string{os.Getenv("SUDO_USER"), "nobody"} {
		if candidate == "" || candidate == "root" {
			continue
		}
		u, err := users.Lookup(candidate)
		if err != nil || u.Uid == "0" || u.Gid == "0" {
			continue
		}
		return candidate
	}

	t.Skip("running as root with no unprivileged account to run a controller as")
	return ""
}

// testDataDir is the data directory a test manager stages its plugin copies
// in. A controller running as another user has to be able to walk down to the
// copy it is told to execute, and t.TempDir makes its directories 0700, so
// under root the path is opened just far enough to be walked into: traversable
// but not listable, and writable by nobody but the test process.
func testDataDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if os.Geteuid() != 0 {
		return dir
	}

	base := filepath.Clean(os.TempDir())
	if !strings.HasPrefix(dir, base+string(filepath.Separator)) {
		// Not under the temporary directory after all; the one directory the
		// test owns is all this may touch.
		must.NoError(t, os.Chmod(dir, 0o711))
		return dir
	}
	for p := dir; p != base; p = filepath.Dir(p) {
		must.NoError(t, os.Chmod(p, 0o711))
	}
	return dir
}

func testAdmissionConfig(t *testing.T, pluginDir string, controllers ...*config.AdmissionControllerConfig) *config.AdmissionConfig {
	t.Helper()

	cfg := config.DefaultAdmissionConfig()
	cfg.PluginDir = pluginDir
	cfg.Controllers = controllers
	must.NoError(t, cfg.Canonicalize())
	return cfg
}

func testManager(t *testing.T, cfg *config.AdmissionConfig) *Manager {
	t.Helper()

	m, err := NewManager(ManagerConfig{
		Logger:    testLogger(t),
		Admission: cfg,
		DataDir:   testDataDir(t),
	})
	must.NoError(t, err)
	t.Cleanup(m.Shutdown)
	return m
}

func testLogger(t *testing.T) hclog.Logger {
	w := &testWriter{t: t}
	t.Cleanup(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.done = true
	})
	return hclog.New(&hclog.LoggerOptions{
		Name:   t.Name(),
		Output: w,
		Level:  hclog.Debug,
	})
}

// testWriter sends plugin and manager logs to the test log, and stops writing
// once the test is over so a late restart cannot panic on a finished test.
type testWriter struct {
	t    *testing.T
	mu   sync.Mutex
	done bool
}

func (w *testWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.done {
		w.t.Logf("%s", strings.TrimRight(string(p), "\n"))
	}
	return len(p), nil
}

// environmentOf runs Mutate on a controller that echoes its environment and
// returns it as a sorted list.
func environmentOf(t *testing.T, c *Controller) []string {
	t.Helper()

	resp, err := c.Mutate(context.Background(), &proto.MutateRequest{})
	must.NoError(t, err)
	env := append([]string{}, resp.GetWarnings()...)
	sort.Strings(env)
	return env
}
