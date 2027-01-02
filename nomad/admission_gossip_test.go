// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/admission"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/open-wander/wander/testutil"
)

// logSink collects what a server logged, so a test can check what an operator
// would be told.
type logSink struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	done bool
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return len(p), nil
	}
	return s.buf.Write(p)
}

func (s *logSink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// captureLogs replaces a server's logger with one a test can read back. The
// sink stops recording when the test ends, because a server's goroutines
// outlive the test's own buffer.
func captureLogs(t *testing.T, s *Server) *logSink {
	t.Helper()

	sink := &logSink{}
	t.Cleanup(func() {
		sink.mu.Lock()
		sink.done = true
		sink.mu.Unlock()
	})
	s.logger = hclog.NewInterceptLogger(&hclog.LoggerOptions{Output: sink, Level: hclog.Warn})
	return sink
}

// configuredAdmission gives a server a manager built from the given controller
// names, without starting anything behind them. The gossip tag is a property of
// the configuration, so this is enough to exercise what the peers see.
func configuredAdmission(t *testing.T, s *Server, names ...string) {
	t.Helper()

	cfg := config.DefaultAdmissionConfig()
	cfg.PluginDir = t.TempDir()
	for _, name := range names {
		cfg.Controllers = append(cfg.Controllers, &config.AdmissionControllerConfig{
			Name:   name,
			Plugin: name,
			SHA256: strings.Repeat("a", 64),
		})
	}
	must.NoError(t, cfg.Canonicalize())

	manager, err := admission.NewManager(admission.ManagerConfig{
		Logger:    s.logger,
		Admission: cfg,
		DataDir:   t.TempDir(),
	})
	must.NoError(t, err)
	s.admission = manager
}

func admissionTag(t *testing.T, s *Server) (string, bool) {
	t.Helper()
	value, ok := s.serf.LocalMember().Tags[wanderAdmissionTag]
	return value, ok
}

// TestServer_AdmissionGossipTag_AbsentWithNoControllers checks that a server
// with no admission block carries no tag at all, so that a peer can tell it
// apart from one configured differently.
func TestServer_AdmissionGossipTag_AbsentWithNoControllers(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	_, ok := admissionTag(t, s)
	must.False(t, ok)

	// And nothing to publish, so nothing changes.
	must.NoError(t, s.setAdmissionGossipTag())
	_, ok = admissionTag(t, s)
	must.False(t, ok)
}

// TestServer_AdmissionGossipTag_Published checks that the fingerprint reaches
// the gossip pool, that the other tags survive it, and that it goes again when
// the configuration does.
func TestServer_AdmissionGossipTag_Published(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	before := s.serf.LocalMember().Tags["region"]
	must.NotEq(t, "", before)

	configuredAdmission(t, s, "labeller")
	must.NoError(t, s.setAdmissionGossipTag())

	tag, ok := admissionTag(t, s)
	must.True(t, ok)
	must.Eq(t, s.admission.GossipFingerprint(), tag)
	// Serf replaces the whole tag set, so the rest has to be carried over.
	must.Eq(t, before, s.serf.LocalMember().Tags["region"])

	// A different configuration is a different fingerprint.
	configuredAdmission(t, s, "labeller", "auditor")
	must.NoError(t, s.setAdmissionGossipTag())
	changed, _ := admissionTag(t, s)
	must.NotEq(t, tag, changed)

	// And removing the controllers removes the tag.
	configuredAdmission(t, s)
	must.NoError(t, s.setAdmissionGossipTag())
	_, ok = admissionTag(t, s)
	must.False(t, ok)
	must.Eq(t, before, s.serf.LocalMember().Tags["region"])
}

// TestServer_WarnAdmissionMismatch checks the warning an operator is given when
// a region's servers do not agree about admission, and that a steady
// disagreement is said once rather than on every gossip refresh.
func TestServer_WarnAdmissionMismatch(t *testing.T) {
	ci.Parallel(t)

	cfg := func(c *Config) {
		c.NumSchedulers = 0
		c.BootstrapExpect = 2
	}
	s1, cleanupS1 := TestServer(t, cfg)
	defer cleanupS1()
	s2, cleanupS2 := TestServer(t, cfg)
	defer cleanupS2()
	TestJoin(t, s1, s2)
	testutil.WaitForLeader(t, s1.RPC)
	testutil.WaitForLeader(t, s2.RPC)

	logs := captureLogs(t, s1)

	// Both have none configured, so there is nothing to say.
	s1.warnAdmissionMismatch()
	must.StrNotContains(t, logs.String(), "different admission controller configuration")

	// The peer gains controllers and this server does not.
	configuredAdmission(t, s2, "labeller")
	must.NoError(t, s2.setAdmissionGossipTag())
	waitForPeerAdmissionTag(t, s1, s2.serf.LocalMember().Name,
		s2.admission.GossipFingerprint())

	s1.warnAdmissionMismatch()
	must.StrContains(t, logs.String(), "different admission controller configuration")
	must.StrContains(t, logs.String(), s2.serf.LocalMember().Name)
	// This server has none, which is the difference worth naming.
	must.StrContains(t, logs.String(), "none configured")

	// Said once, not on every refresh.
	lines := strings.Count(logs.String(), "different admission controller configuration")
	s1.warnAdmissionMismatch()
	s1.warnAdmissionMismatch()
	must.Eq(t, lines, strings.Count(logs.String(), "different admission controller configuration"))

	// A peer that changes to yet another configuration is reported again.
	configuredAdmission(t, s2, "labeller", "auditor")
	must.NoError(t, s2.setAdmissionGossipTag())
	waitForPeerAdmissionTag(t, s1, s2.serf.LocalMember().Name,
		s2.admission.GossipFingerprint())

	s1.warnAdmissionMismatch()
	must.Greater(t, lines, strings.Count(logs.String(), "different admission controller configuration"))

	// Once this server matches, the peer is forgotten and nothing more is
	// said about it.
	s1.admission = s2.admission
	must.NoError(t, s1.setAdmissionGossipTag())
	agreed := strings.Count(logs.String(), "different admission controller configuration")
	s1.warnAdmissionMismatch()
	must.Eq(t, agreed, strings.Count(logs.String(), "different admission controller configuration"))
	must.MapLen(t, 0, s1.admissionWarned)
}

func waitForPeerAdmissionTag(t *testing.T, s *Server, peer, want string) {
	t.Helper()

	testutil.WaitForResult(func() (bool, error) {
		for _, member := range s.serf.Members() {
			if member.Name == peer {
				return member.Tags[wanderAdmissionTag] == want, nil
			}
		}
		return false, nil
	}, func(error) {
		t.Fatalf("the peer %q did not advertise the admission fingerprint %q", peer, want)
	})
}

// TestServer_WarnAdmissionMismatch_IgnoresOtherRegions checks that a server of
// another region is left alone: it has its own Raft and its own operator, and
// its rules are not this region's business.
func TestServer_WarnAdmissionMismatch_IgnoresOtherRegions(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
		c.Region = "region-one"
	})
	defer cleanupS1()
	s2, cleanupS2 := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
		c.Region = "region-two"
	})
	defer cleanupS2()
	TestJoin(t, s1, s2)

	testutil.WaitForResult(func() (bool, error) {
		return len(s1.serf.Members()) == 2, nil
	}, func(error) {
		t.Fatal("the servers did not join")
	})

	logs := captureLogs(t, s1)
	configuredAdmission(t, s2, "labeller")
	must.NoError(t, s2.setAdmissionGossipTag())
	waitForPeerAdmissionTag(t, s1, s2.serf.LocalMember().Name,
		s2.admission.GossipFingerprint())

	s1.warnAdmissionMismatch()
	time.Sleep(10 * time.Millisecond)
	must.StrNotContains(t, logs.String(), "different admission controller configuration")
	must.MapLen(t, 0, s1.admissionWarned)
}
