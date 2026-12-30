// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/updates/updatecheck"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/version"
	"github.com/shoenig/test/must"
)

const testClusterID = "8c1f7a1e-6b0c-4f3e-9d55-0f6b3b1f0a11"

type fakeUpdateCheckCluster struct {
	leader bool
	meta   *structs.ClusterMetadata
	err    error
}

func (f fakeUpdateCheckCluster) IsLeader() bool { return f.leader }

func (f fakeUpdateCheckCluster) ClusterMetadata() (*structs.ClusterMetadata, error) {
	return f.meta, f.err
}

// updateCheckRecorder is an update service that records what it receives.
type updateCheckRecorder struct {
	*httptest.Server
	lock     sync.Mutex
	requests []*http.Request
	bodies   []string
}

func (r *updateCheckRecorder) received() []string {
	r.lock.Lock()
	defer r.lock.Unlock()
	return append([]string(nil), r.bodies...)
}

func newUpdateCheckRecorder(t *testing.T, status int, reply string) *updateCheckRecorder {
	t.Helper()
	r := &updateCheckRecorder{}
	r.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.lock.Lock()
		r.requests = append(r.requests, req)
		r.bodies = append(r.bodies, string(body))
		r.lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(r.Close)
	return r
}

func updateCheckConfig(t *testing.T, server bool) *Config {
	t.Helper()
	conf := DefaultConfig()
	conf.Version = &version.VersionInfo{Version: "0.3.0"}
	conf.DataDir = t.TempDir()
	conf.Server.Enabled = server
	conf.Client.Enabled = !server
	return conf
}

func fakeEnv(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

func testUpdateChecker(t *testing.T, conf *Config, cluster updateCheckCluster, srv *updateCheckRecorder) (*updateChecker, *bytes.Buffer) {
	t.Helper()
	logs := new(bytes.Buffer)
	logger := hclog.New(&hclog.LoggerOptions{Output: logs, Level: hclog.Debug})
	u := newUpdateChecker(conf, cluster, logger, fakeEnv(nil))
	must.NotNil(t, u)
	if srv != nil {
		u.client.BaseURL = srv.URL
		u.client.HTTPClient = srv.Client()
	}
	return u, logs
}

func TestUpdateCheck_Controls(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name       string
		configure  func(*Config)
		env        map[string]string
		expectOff  bool
		expectNoID bool
	}{
		{name: "default"},
		{name: "config off", configure: func(c *Config) { c.DisableUpdateCheck = new(true) }, expectOff: true},
		{name: "config unset", configure: func(c *Config) { c.DisableUpdateCheck = nil }, expectOff: true},
		{name: "wander variable", env: map[string]string{"WANDER_DISABLE_UPDATE_CHECK": "1"}, expectOff: true},
		{name: "checkpoint variable", env: map[string]string{"CHECKPOINT_DISABLE": "anything"}, expectOff: true},
		{name: "continuous integration", env: map[string]string{"CI": "true"}, expectOff: true},
		{name: "empty variables", env: map[string]string{"WANDER_DISABLE_UPDATE_CHECK": "", "CHECKPOINT_DISABLE": "", "WANDER_DISABLE_USAGE_REPORTING": ""}},
		{
			name:      "variable wins over config",
			configure: func(c *Config) { c.DisableUpdateCheck = new(false) },
			env:       map[string]string{"WANDER_DISABLE_UPDATE_CHECK": "1"},
			expectOff: true,
		},
		{name: "config leaves out IDs", configure: func(c *Config) { c.DisableAnonymousSignature = true }, expectNoID: true},
		{name: "variable leaves out IDs", env: map[string]string{"WANDER_DISABLE_USAGE_REPORTING": "1"}, expectNoID: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conf := updateCheckConfig(t, true)
			if tc.configure != nil {
				tc.configure(conf)
			}
			cluster := fakeUpdateCheckCluster{leader: true, meta: &structs.ClusterMetadata{ClusterID: testClusterID}}
			u := newUpdateChecker(conf, cluster, hclog.NewNullLogger(), fakeEnv(tc.env))
			if tc.expectOff {
				must.Nil(t, u)
				return
			}
			must.NotNil(t, u)

			req := u.request()
			if tc.expectNoID {
				must.Eq(t, "", req.InstanceID)
				must.Eq(t, "", req.ClusterID)
				must.FileNotExists(t, filepath.Join(conf.DataDir, updateCheckIDFile))
			} else {
				must.True(t, validUpdateCheckID(req.InstanceID))
				must.True(t, validUpdateCheckID(req.ClusterID))
			}
		})
	}
}

func TestUpdateCheck_Defaults(t *testing.T) {
	ci.Parallel(t)

	enabled := func(c *Config) bool { return !updateCheckDisabled(c, fakeEnv(nil)) }

	must.True(t, enabled(DefaultConfig()))
	must.False(t, enabled(DevConfig(nil)))

	// An explicit choice in a configuration file wins in both directions.
	must.False(t, enabled(DefaultConfig().Merge(&Config{DisableUpdateCheck: new(true)})))
	must.True(t, enabled(DevConfig(nil).Merge(&Config{DisableUpdateCheck: new(false)})))
}

// The agents that tests start must never contact the real service.
func TestUpdateCheck_TestAgentIsOff(t *testing.T) {
	ci.Parallel(t)

	a := &TestAgent{T: t, Name: t.Name()}
	must.True(t, updateCheckDisabled(a.config(), fakeEnv(nil)))
}

func TestUpdateCheck_Request(t *testing.T) {
	ci.Parallel(t)

	meta := &structs.ClusterMetadata{ClusterID: testClusterID}
	cases := []struct {
		name          string
		server        bool
		cluster       fakeUpdateCheckCluster
		expectRole    string
		expectCluster bool
	}{
		{name: "leader", server: true, cluster: fakeUpdateCheckCluster{leader: true, meta: meta}, expectRole: "server", expectCluster: true},
		{name: "follower", server: true, cluster: fakeUpdateCheckCluster{meta: meta}, expectRole: "server"},
		{name: "leader without metadata", server: true, cluster: fakeUpdateCheckCluster{leader: true}, expectRole: "server"},
		{name: "leader with a state error", server: true, cluster: fakeUpdateCheckCluster{leader: true, err: errors.New("no")}, expectRole: "server"},
		{name: "client", cluster: fakeUpdateCheckCluster{leader: true, meta: meta}, expectRole: "client"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newUpdateCheckRecorder(t, http.StatusOK, `{"product":"wander","latest":"0.3.0","release_notes_url":"https://github.com/open-wander/wander/releases/tag/wander-v0.3.0","advisories":[]}`)
			u, _ := testUpdateChecker(t, updateCheckConfig(t, tc.server), tc.cluster, srv)
			must.NoError(t, u.check(context.Background()))

			bodies := srv.received()
			must.Len(t, 1, bodies)
			must.StrNotContains(t, bodies[0], testClusterID)
			must.Eq(t, http.MethodPost, srv.requests[0].Method)
			must.Eq(t, "/v1/wander/check", srv.requests[0].URL.Path)
			must.Eq(t, "Wander/0.3.0", srv.requests[0].UserAgent())

			var got map[string]string
			must.NoError(t, json.Unmarshal([]byte(bodies[0]), &got))
			must.True(t, validUpdateCheckID(got["instance_id"]))
			delete(got, "instance_id")
			expect := map[string]string{
				"version": "0.3.0",
				"os":      allowedOrOther(runtime.GOOS, "linux", "darwin", "windows", "freebsd"),
				"arch":    allowedOrOther(runtime.GOARCH, "amd64", "arm64", "arm"),
				"role":    tc.expectRole,
			}
			if tc.expectCluster {
				expect["cluster_id"] = deriveUpdateCheckClusterID(testClusterID)
			}
			must.Eq(t, expect, got)
		})
	}
}

// A changed derivation would count every cluster as a new one.
func TestUpdateCheck_ClusterIDDerivation(t *testing.T) {
	ci.Parallel(t)
	must.Eq(t, "115b8d7d98a6a72eb38cfb72565846c9", deriveUpdateCheckClusterID(testClusterID))
}

func TestUpdateCheck_InstanceID(t *testing.T) {
	ci.Parallel(t)

	dir := t.TempDir()
	path := filepath.Join(dir, updateCheckIDFile)

	first, err := updateCheckInstanceID(dir)
	must.NoError(t, err)
	must.True(t, validUpdateCheckID(first))
	info, err := os.Stat(path)
	must.NoError(t, err)
	if runtime.GOOS != "windows" {
		must.Eq(t, 0o600, info.Mode().Perm())
	}

	again, err := updateCheckInstanceID(dir)
	must.NoError(t, err)
	must.Eq(t, first, again)

	// A missing or damaged file gives a new ID.
	must.NoError(t, os.Remove(path))
	replaced, err := updateCheckInstanceID(dir)
	must.NoError(t, err)
	must.NotEq(t, first, replaced)

	for _, damaged := range []string{"", "short", strings.Repeat("z", 32), replaced + "00", strings.Repeat("A", 32)} {
		must.NoError(t, os.WriteFile(path, []byte(damaged), 0o600))
		id, err := updateCheckInstanceID(dir)
		must.NoError(t, err)
		must.True(t, validUpdateCheckID(id))
		must.NotEq(t, damaged, id)
	}

	entries, err := os.ReadDir(dir)
	must.NoError(t, err)
	must.Len(t, 1, entries)
}

func TestUpdateCheck_NoStableIDSendsNone(t *testing.T) {
	ci.Parallel(t)

	conf := updateCheckConfig(t, false)
	conf.DataDir = filepath.Join(conf.DataDir, "missing")
	u, _ := testUpdateChecker(t, conf, nil, nil)
	must.Eq(t, "", u.request().InstanceID)

	conf.DataDir = ""
	u, _ = testUpdateChecker(t, conf, nil, nil)
	must.Eq(t, "", u.request().InstanceID)
}

func TestUpdateCheck_Reply(t *testing.T) {
	ci.Parallel(t)

	const notes = `"release_notes_url":"https://github.com/open-wander/wander/releases/tag/wander-v0.3.1"`
	advisory := func(id, fixed, components string) string {
		return `{"id":"` + id + `","introduced":"0.0.0","fixed":"` + fixed + `","severity":"high",` + components +
			`"url":"https://github.com/open-wander/wander/security/advisories/` + id + `"}`
	}

	cases := []struct {
		name      string
		status    int
		reply     string
		contain   []string
		absent    []string
		expectErr bool
	}{
		{
			name:   "same version",
			reply:  `{"product":"wander","latest":"0.3.0",` + notes + `,"advisories":[` + advisory("GHSA-aaaa-bbbb-cccc", "0.3.0", "") + `]}`,
			absent: []string{"update.available", "update.security"},
		},
		{
			name:    "newer version",
			reply:   `{"product":"wander","latest":"0.3.1",` + notes + `,"advisories":[]}`,
			contain: []string{"[INFO]", "update.available", "latest=0.3.1", "releases/tag/wander-v0.3.1"},
			absent:  []string{"update.security"},
		},
		{
			name: "several advisories",
			reply: `{"product":"wander","latest":"0.3.2",` + notes + `,"advisories":[` +
				advisory("GHSA-2222-2222-2222", "0.3.2", "") + `,` + advisory("GHSA-3333-3333-3333", "0.3.1", "") + `,` +
				advisory("GHSA-4444-4444-4444", "0.3.1", `"components":["server"],`) + `]}`,
			contain: []string{"[WARN]", "GHSA-2222-2222-2222", "fixed=0.3.2", "GHSA-3333-3333-3333", "fixed=0.3.1"},
			absent:  []string{"GHSA-4444-4444-4444"},
		},
		{
			name:      "link to another host",
			reply:     `{"product":"wander","latest":"0.3.1","release_notes_url":"https://example.com/x","advisories":[]}`,
			absent:    []string{"example.com", "update.available"},
			expectErr: true,
		},
		{name: "malformed", reply: `{"latest":`, expectErr: true},
		{name: "oversized", reply: strings.Repeat(" ", 20<<10), expectErr: true},
		{name: "server error", status: http.StatusInternalServerError, reply: `{}`, expectErr: true},
		{name: "redirect", status: http.StatusFound, reply: `{}`, expectErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.status == 0 {
				tc.status = http.StatusOK
			}
			srv := newUpdateCheckRecorder(t, tc.status, tc.reply)
			u, logs := testUpdateChecker(t, updateCheckConfig(t, false), nil, srv)
			err := u.check(context.Background())
			for _, s := range tc.contain {
				must.StrContains(t, logs.String(), s)
			}
			for _, s := range tc.absent {
				must.StrNotContains(t, logs.String(), s)
			}
			if tc.expectErr {
				must.Error(t, err)
				must.Eq(t, 1, strings.Count(logs.String(), "\n"))
				must.StrContains(t, logs.String(), "[DEBUG]")
				return
			}
			must.NoError(t, err)
		})
	}
}

// The real loop, against a real leader: one check at startup, no second one
// before the interval, and none after the agent stops.
func TestUpdateCheck_RunOnLeader(t *testing.T) {
	ci.Parallel(t)

	srv := newUpdateCheckRecorder(t, http.StatusOK, `{"product":"wander","latest":"0.3.0","release_notes_url":"https://github.com/open-wander/wander/releases/tag/wander-v0.3.0","advisories":[]}`)
	a := NewTestAgent(t, t.Name(), nil)
	defer a.Shutdown()

	cluster := serverClusterMetadata{a.Agent}
	waitUntil := time.Now().Add(20 * time.Second)
	for {
		if meta, err := cluster.ClusterMetadata(); err == nil && meta != nil && cluster.IsLeader() {
			break
		}
		must.True(t, time.Now().Before(waitUntil), must.Sprint("no cluster metadata"))
		time.Sleep(20 * time.Millisecond)
	}
	meta, err := cluster.ClusterMetadata()
	must.NoError(t, err)

	u, _ := testUpdateChecker(t, updateCheckConfig(t, true), cluster, srv)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	waits := make(chan time.Duration, 4)
	tick := make(chan time.Time)
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.run(ctx, updatecheck.Options{After: func(d time.Duration) <-chan time.Time {
			waits <- d
			return tick
		}})
	}()

	must.LessEq(t, 30*time.Second, <-waits)
	must.Len(t, 0, srv.received())
	tick <- time.Now()
	must.GreaterEq(t, 23*time.Hour, <-waits)
	cancel()
	<-done

	bodies := srv.received()
	must.Len(t, 1, bodies)
	must.StrContains(t, bodies[0], `"cluster_id":"`+deriveUpdateCheckClusterID(meta.ClusterID)+`"`)
}
