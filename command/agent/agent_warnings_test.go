// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/shoenig/test/must"
)

const (
	bothNamesWarning = "both names of a client option are set"
	auditWarning     = "the audit block has no effect: no audit events are written to its sinks"
)

var clientOptionPairs = []struct{ current, legacy string }{
	{"driver.denylist", "driver.blacklist"},
	{"driver.allowlist", "driver.whitelist"},
	{"user.denylist", "user.blacklist"},
	{"env.denylist", "env.blacklist"},
	{"fingerprint.denylist", "fingerprint.blacklist"},
	{"fingerprint.allowlist", "fingerprint.whitelist"},
	{"docker.caps.allowlist", "docker.caps.whitelist"},
}

func ignoredConfigOutput(c *Config) string {
	var buf bytes.Buffer
	warnIgnoredConfig(hclog.New(&hclog.LoggerOptions{Output: &buf, Level: hclog.Warn}), c)
	return buf.String()
}

func TestWarnIgnoredConfig_LegacyClientOptions(t *testing.T) {
	ci.Parallel(t)

	for _, pair := range clientOptionPairs {
		cases := []struct {
			name     string
			options  map[string]string
			disabled bool
			warn     bool
		}{
			{name: "both", options: map[string]string{pair.current: "secretcurrent", pair.legacy: "secretlegacy"}, warn: true},
			{name: "empty current", options: map[string]string{pair.current: "", pair.legacy: "secretlegacy"}, warn: true},
			{name: "current only", options: map[string]string{pair.current: "a"}},
			{name: "legacy only", options: map[string]string{pair.legacy: "a"}},
			{name: "client disabled", options: map[string]string{pair.current: "a", pair.legacy: "b"}, disabled: true},
		}
		for _, tc := range cases {
			t.Run(pair.current+"/"+tc.name, func(t *testing.T) {
				out := ignoredConfigOutput(&Config{Client: &ClientConfig{Enabled: !tc.disabled, Options: tc.options}})
				if !tc.warn {
					must.StrNotContains(t, out, bothNamesWarning)
					return
				}
				must.Eq(t, 1, strings.Count(out, bothNamesWarning))
				must.StrContains(t, out, "used="+pair.current+" ignored="+pair.legacy)
				must.StrNotContains(t, out, "secret")
			})
		}
	}
}

func TestWarnIgnoredConfig_LegacyClientOptionsAcrossFiles(t *testing.T) {
	ci.Parallel(t)

	file := func(key string) string {
		return "client {\n  enabled = true\n  options = {\n    \"" + key + "\" = \"a\"\n  }\n}\n"
	}
	for _, pair := range clientOptionPairs {
		for name, keys := range map[string][]string{
			"current first": {pair.current, pair.legacy},
			"legacy first":  {pair.legacy, pair.current},
		} {
			t.Run(pair.current+"/"+name, func(t *testing.T) {
				dir := t.TempDir()
				merged := DefaultConfig()
				for i, key := range keys {
					path := filepath.Join(dir, []string{"a.hcl", "b.hcl"}[i])
					must.NoError(t, os.WriteFile(path, []byte(file(key)), 0o600))
					loaded, err := LoadConfig(path)
					must.NoError(t, err)
					merged = merged.Merge(loaded)
				}
				must.StrContains(t, ignoredConfigOutput(merged), "used="+pair.current+" ignored="+pair.legacy)
			})
		}
	}
}

// A docker plugin block with its own config replaces the one built from the
// client options, so neither name is read then.
func TestWarnIgnoredConfig_DockerCapsWithPluginBlock(t *testing.T) {
	ci.Parallel(t)

	for _, tc := range []struct {
		name    string
		plugins []*config.PluginConfig
		warn    bool
	}{
		{name: "plugin config", plugins: []*config.PluginConfig{{Name: "docker", Config: map[string]any{"allow_privileged": true}}}},
		{name: "plugin block without config", plugins: []*config.PluginConfig{{Name: "docker"}}, warn: true},
		{name: "other plugin config", plugins: []*config.PluginConfig{{Name: "raw_exec", Config: map[string]any{}}}, warn: true},
		{
			name:    "later block without config",
			plugins: []*config.PluginConfig{{Name: "docker", Config: map[string]any{}}, {Name: "docker"}},
			warn:    true,
		},
		{
			name:    "later block with config",
			plugins: []*config.PluginConfig{{Name: "docker"}, {Name: "docker", Config: map[string]any{}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := ignoredConfigOutput(&Config{
				Client: &ClientConfig{Enabled: true, Options: map[string]string{
					"docker.caps.allowlist": "a",
					"docker.caps.whitelist": "b",
				}},
				Plugins: tc.plugins,
			})
			must.Eq(t, tc.warn, strings.Contains(out, "used=docker.caps.allowlist"))
		})
	}
}

func TestWarnIgnoredConfig_DevDefaults(t *testing.T) {
	ci.Parallel(t)

	mode, err := newDevModeConfig(true, false)
	must.NoError(t, err)
	out := ignoredConfigOutput(DevConfig(mode))
	must.StrNotContains(t, out, bothNamesWarning)
	must.StrNotContains(t, out, "audit block")
}

func TestWarnIgnoredConfig_AuditBlock(t *testing.T) {
	ci.Parallel(t)

	sinks := []*config.AuditSink{{Name: "file"}}
	filters := []*config.AuditFilter{{Name: "f"}}

	for _, tc := range []struct {
		name  string
		audit *config.AuditConfig
		warn  bool
	}{
		{name: "no block"},
		{name: "default empty block", audit: DefaultConfig().Audit},
		{name: "enabled", audit: &config.AuditConfig{Enabled: new(true)}, warn: true},
		{name: "disabled", audit: &config.AuditConfig{Enabled: new(false)}},
		{name: "sink only", audit: &config.AuditConfig{Sinks: sinks}, warn: true},
		{name: "filter only", audit: &config.AuditConfig{Filters: filters}, warn: true},
		{name: "disabled with sink", audit: &config.AuditConfig{Enabled: new(false), Sinks: sinks}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := ignoredConfigOutput(&Config{Audit: tc.audit})
			must.Eq(t, tc.warn, strings.Contains(out, auditWarning))
		})
	}
}

// Start-up warnings are for the operator once, not again on every reload or
// for every HTTP listener.
func TestNewAgent_IgnoredConfigWarnedOnce(t *testing.T) {
	ci.Parallel(t)

	logs := &testlog.Buffer{}
	a := &TestAgent{
		T:    t,
		Name: t.Name(),
		ConfigCallback: func(c *Config) {
			c.Client.Options["driver.denylist"] = "exec"
			c.Client.Options["driver.blacklist"] = "java"
			c.Audit = &config.AuditConfig{Enabled: new(true)}
		},
		Enterprise: EnterpriseTestAgent,
		logger:     hclog.NewInterceptLogger(&hclog.LoggerOptions{Output: logs, Level: hclog.Warn}),
	}
	a.Start()
	defer a.Shutdown()

	must.NoError(t, a.Agent.Reload(a.Config.Copy()))

	out := logs.String()
	must.Eq(t, 1, strings.Count(out, bothNamesWarning))
	must.Eq(t, 1, strings.Count(out, auditWarning))
}

const (
	uiClientCertWarning = "present no client certificate"
	uiTrustWarning      = "do not trust the agent's certificate"

	testTLSDir = "../../helper/tlsutil/testdata/"
)

func uiTLSConfig(advertise string, verifyClient bool) *Config {
	return &Config{
		AdvertiseAddrs: &AdvertiseAddrs{HTTP: advertise},
		TLSConfig: &config.TLSConfig{
			EnableHTTP:        true,
			VerifyHTTPSClient: verifyClient,
			CAFile:            testTLSDir + "nomad-agent-ca.pem",
			CertFile:          testTLSDir + "global-server-nomad.pem",
			KeyFile:           testTLSDir + "global-server-nomad-key.pem",
		},
	}
}

func TestWarnUIClientTLS(t *testing.T) {
	ci.Parallel(t)

	const (
		ca   = testTLSDir + "nomad-agent-ca.pem"
		cert = testTLSDir + "global-client-nomad.pem"
		key  = testTLSDir + "global-client-nomad-key.pem"
	)
	local, remote := "127.0.0.1:4646", "10.0.0.1:4646"

	missingCert := uiTLSConfig(local, false)
	missingCert.TLSConfig.CertFile = testTLSDir + "absent.pem"

	// A chain the test controls: the agent serves a leaf and its intermediate,
	// and only the root is trusted.
	root := newTestCert(t, nil, true, time.Now().Add(time.Hour))
	intermediate := newTestCert(t, root, true, time.Now().Add(time.Hour))
	leaf := newTestCert(t, intermediate, false, time.Now().Add(time.Hour))
	expired := newTestCert(t, root, false, time.Now().Add(-time.Minute))
	rootFile := root.writeCert(t)
	chained := func(advertise string) *Config {
		c := uiTLSConfig(advertise, false)
		c.TLSConfig.CertFile = leaf.writeCert(t, intermediate)
		c.TLSConfig.KeyFile = leaf.writeKey(t)
		return c
	}
	expiredConfig := uiTLSConfig(local, false)
	expiredConfig.TLSConfig.CertFile = expired.writeCert(t)
	expiredConfig.TLSConfig.KeyFile = expired.writeKey(t)

	// Windows would need the platform verifier without an explicit CA, so the
	// trust check is skipped there.
	systemRootsChecked := runtime.GOOS != "windows"

	for _, tc := range []struct {
		name       string
		config     *Config
		client     *api.TLSConfig
		clientCert bool
		trust      bool
		errText    string
	}{
		{name: "no CA", config: uiTLSConfig(local, false), client: &api.TLSConfig{}, trust: systemRootsChecked},
		{name: "correct CA", config: uiTLSConfig(local, false), client: &api.TLSConfig{CACert: ca}},
		{name: "address not in certificate", config: uiTLSConfig(remote, false), client: &api.TLSConfig{CACert: ca}, trust: true},
		{name: "server name set", config: uiTLSConfig(remote, false), client: &api.TLSConfig{CACert: ca, TLSServerName: "server.global.nomad"}},
		{name: "skip verify", config: uiTLSConfig(remote, false), client: &api.TLSConfig{Insecure: true}},
		{name: "verify client without pair", config: uiTLSConfig(local, true), client: &api.TLSConfig{CACert: ca}, clientCert: true},
		{name: "verify client with pair", config: uiTLSConfig(local, true), client: &api.TLSConfig{CACert: ca, ClientCert: cert, ClientKey: key}},
		{name: "verify client with half a pair", config: uiTLSConfig(local, true), client: &api.TLSConfig{CACert: ca, ClientCert: cert}},
		{name: "verify client and no CA", config: uiTLSConfig(local, true), client: &api.TLSConfig{}, clientCert: true, trust: systemRootsChecked},
		{name: "no client TLS settings", config: uiTLSConfig(local, true), clientCert: true, trust: systemRootsChecked},
		{name: "unreadable agent certificate", config: missingCert, client: &api.TLSConfig{}},
		{name: "no tls block", config: &Config{}, client: &api.TLSConfig{}},
		{name: "no advertise block", config: &Config{TLSConfig: uiTLSConfig(local, false).TLSConfig}, client: &api.TLSConfig{CACert: ca}},
		{name: "hostname in certificate", config: uiTLSConfig("localhost:4646", false), client: &api.TLSConfig{CACert: ca}},
		{name: "hostname not in certificate", config: uiTLSConfig("wander.example:4646", false), client: &api.TLSConfig{CACert: ca}, trust: true},
		{name: "IPv6 address in certificate", config: chained("[::1]:4646"), client: &api.TLSConfig{CACert: rootFile}},
		{name: "IPv6 address not in certificate", config: chained("[2001:db8::1]:4646"), client: &api.TLSConfig{CACert: rootFile}, trust: true},
		{name: "intermediate in cert_file", config: chained(local), client: &api.TLSConfig{CACert: rootFile}},
		{name: "expired certificate", config: expiredConfig, client: &api.TLSConfig{CACert: rootFile}, trust: true, errText: "expired"},
		{name: "address without host", config: uiTLSConfig(":4646", false), client: &api.TLSConfig{CACert: ca}, trust: true, errText: "the advertised HTTP address has no host"},
		{name: "address without host and server name set", config: uiTLSConfig(":4646", false), client: &api.TLSConfig{CACert: ca, TLSServerName: "server.global.nomad"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := hclog.New(&hclog.LoggerOptions{Output: &buf, Level: hclog.Warn})
			warnUIClientTLS(logger, tc.config, &api.Config{TLSConfig: tc.client})
			out := buf.String()
			must.Eq(t, tc.clientCert, strings.Contains(out, uiClientCertWarning))
			must.Eq(t, tc.trust, strings.Contains(out, uiTrustWarning))
			must.StrContains(t, out, tc.errText)
		})
	}
}

const (
	unverifiedServersWarning = "ACLs are enabled but servers are not verified by certificate"
	uncheckedNamesWarning    = "ACLs are enabled but server certificates are not checked by name"
	noGossipKeyWarning       = "no gossip encryption key is set either"
)

func TestWarnUnverifiedServers(t *testing.T) {
	ci.Parallel(t)

	const key = "cg8StVXbQJ0gPvMd9o7yrg=="

	keyringDir := t.TempDir()
	must.NoError(t, initKeyring(filepath.Join(keyringDir, serfKeyring), key, hclog.NewNullLogger()))

	verified := &config.TLSConfig{EnableRPC: true, VerifyServerHostname: true}

	for _, tc := range []struct {
		name   string
		mutate func(*Config)
		warn   bool
		byName bool
		noKey  bool
	}{
		{name: "no protection", warn: true, noKey: true},
		{name: "ACLs off", mutate: func(c *Config) { c.ACL.Enabled = false }},
		{name: "client only", mutate: func(c *Config) { c.Server.Enabled = false }},
		{name: "dev mode", mutate: func(c *Config) { c.DevMode = true }},
		{name: "no acl block", mutate: func(c *Config) { c.ACL = nil }},
		{name: "no server block", mutate: func(c *Config) { c.Server = nil }},
		{name: "no tls block", mutate: func(c *Config) { c.TLSConfig = nil }, warn: true, noKey: true},
		{name: "encrypt set", mutate: func(c *Config) { c.Server.EncryptKey = key }, warn: true},
		{name: "keyring file on disk", mutate: func(c *Config) { c.DataDir = keyringDir }, warn: true},
		{name: "rpc only", mutate: func(c *Config) { c.TLSConfig = &config.TLSConfig{EnableRPC: true} }, byName: true, noKey: true},
		{
			name:   "verify_server_hostname only",
			mutate: func(c *Config) { c.TLSConfig = &config.TLSConfig{VerifyServerHostname: true} },
			warn:   true,
			noKey:  true,
		},
		{
			name: "rpc only with encrypt set",
			mutate: func(c *Config) {
				c.TLSConfig = &config.TLSConfig{EnableRPC: true}
				c.Server.EncryptKey = key
			},
			byName: true,
		},
		{
			name:   "rpc only in upgrade mode",
			mutate: func(c *Config) { c.TLSConfig = &config.TLSConfig{EnableRPC: true, RPCUpgradeMode: true} },
			warn:   true,
			noKey:  true,
		},
		{name: "rpc and verify_server_hostname", mutate: func(c *Config) { c.TLSConfig = verified }},
		{
			name: "upgrade mode",
			mutate: func(c *Config) {
				c.TLSConfig = verified.Copy()
				c.TLSConfig.RPCUpgradeMode = true
			},
			warn:  true,
			noKey: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{
				DataDir:   t.TempDir(),
				ACL:       &ACLConfig{Enabled: true},
				Server:    &ServerConfig{Enabled: true},
				TLSConfig: &config.TLSConfig{},
			}
			if tc.mutate != nil {
				tc.mutate(c)
			}

			var buf bytes.Buffer
			warnUnverifiedServers(hclog.New(&hclog.LoggerOptions{Output: &buf, Level: hclog.Warn}), c)
			out := buf.String()

			must.Eq(t, tc.warn, strings.Contains(out, unverifiedServersWarning))
			must.Eq(t, tc.byName, strings.Contains(out, uncheckedNamesWarning))
			must.Eq(t, tc.noKey, strings.Contains(out, noGossipKeyWarning))
			must.StrNotContains(t, out, key)
		})
	}
}

func TestNewAgent_UnverifiedServersWarnedOnce(t *testing.T) {
	ci.Parallel(t)

	logs := &testlog.Buffer{}
	a := &TestAgent{
		T:    t,
		Name: t.Name(),
		ConfigCallback: func(c *Config) {
			c.DevMode = false
			c.ACL.Enabled = true
			c.AdvertiseAddrs.HTTP = "127.0.0.1"
			c.AdvertiseAddrs.RPC = "127.0.0.1"
			c.AdvertiseAddrs.Serf = "127.0.0.1"
		},
		Enterprise: EnterpriseTestAgent,
		logger:     hclog.NewInterceptLogger(&hclog.LoggerOptions{Output: logs, Level: hclog.Warn}),
	}
	a.Start()
	defer a.Shutdown()

	must.NoError(t, a.Agent.Reload(a.Config.Copy()))

	out := logs.String()
	must.Eq(t, 1, strings.Count(out, unverifiedServersWarning))
	must.Eq(t, 1, strings.Count(out, noGossipKeyWarning))
}

type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// newTestCert issues a certificate, self-signed when parent is nil.
func newTestCert(t *testing.T, parent *testCert, isCA bool, notAfter time.Time) *testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must.NoError(t, err)
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	must.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "test " + serial.String()},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
		KeyUsage:              x509.KeyUsageDigitalSignature,
	}
	if isCA {
		template.KeyUsage |= x509.KeyUsageCertSign
	} else {
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		template.IPAddresses = []net.IP{net.ParseIP("127.0.0.1"), net.IPv6loopback}
	}

	issuer, signer := template, key
	if parent != nil {
		issuer, signer = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, signer)
	must.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	must.NoError(t, err)
	return &testCert{cert: cert, key: key}
}

// writeCert writes the certificate, followed by the rest of its chain.
func (c *testCert) writeCert(t *testing.T, chain ...*testCert) string {
	t.Helper()
	var out []byte
	for _, one := range append([]*testCert{c}, chain...) {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: one.cert.Raw})...)
	}
	path := filepath.Join(t.TempDir(), "cert.pem")
	must.NoError(t, os.WriteFile(path, out, 0o600))
	return path
}

func (c *testCert) writeKey(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalECPrivateKey(c.key)
	must.NoError(t, err)
	path := filepath.Join(t.TempDir(), "key.pem")
	must.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600))
	return path
}

// Not parallel: it changes uiEnabled, which is false in builds without the ui
// tag, and the environment the UI's API client is configured from.
func TestNewAgent_UIClientTLSWarning(t *testing.T) {
	previous := uiEnabled
	t.Cleanup(func() { uiEnabled = previous })
	for _, name := range []string{"CACERT", "CAPATH", "CLIENT_CERT", "CLIENT_KEY", "TLS_SERVER_NAME", "SKIP_VERIFY"} {
		t.Setenv("WANDER_"+name, "")
		t.Setenv("NOMAD_"+name, "")
	}

	for _, tc := range []struct {
		name  string
		built bool
		http  bool
		ui    bool
		warn  int
	}{
		{name: "tls and ui", built: true, http: true, ui: true, warn: 1},
		{name: "tls off", built: true, ui: true},
		{name: "ui off", built: true, http: true},
		{name: "build without ui", http: true, ui: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uiEnabled = tc.built
			c := DefaultConfig()
			c.Server.Enabled = false
			c.AdvertiseAddrs.HTTP = "127.0.0.1:4646"
			c.TLSConfig = uiTLSConfig("", true).TLSConfig
			c.TLSConfig.EnableHTTP = tc.http
			c.UI.Enabled = tc.ui

			logs := &testlog.Buffer{}
			// With neither mode enabled the agent is refused after the
			// warnings, so nothing is started.
			_, err := NewAgent(c, hclog.NewInterceptLogger(&hclog.LoggerOptions{Output: logs, Level: hclog.Warn}), logs, nil)
			must.ErrorContains(t, err, "must have at least client or server mode enabled")
			must.Eq(t, tc.warn, strings.Count(logs.String(), uiClientCertWarning))
			trust := tc.warn
			if runtime.GOOS == "windows" {
				trust = 0
			}
			must.Eq(t, trust, strings.Count(logs.String(), uiTrustWarning))
		})
	}
}
