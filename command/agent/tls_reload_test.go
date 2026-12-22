// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	metrics "github.com/armon/go-metrics"
	"github.com/hashicorp/go-hclog"
	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/open-wander/wander/version"
	"github.com/shoenig/test/must"
)

func Test_unappliedTLSOptions(t *testing.T) {
	ci.Parallel(t)

	base := func(mutate ...func(*config.TLSConfig)) *config.TLSConfig {
		c := &config.TLSConfig{EnableHTTP: true, EnableRPC: true}
		for _, m := range mutate {
			m(c)
		}
		return c
	}
	hostname := func(c *config.TLSConfig) { c.VerifyServerHostname = true }
	httpsClient := func(c *config.TLSConfig) { c.VerifyHTTPSClient = true }
	minVersion := func(c *config.TLSConfig) { c.TLSMinVersion = "tls11" }
	defaultVersion := func(c *config.TLSConfig) { c.TLSMinVersion = "tls12" }
	ciphers := func(c *config.TLSConfig) { c.TLSCipherSuites = "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384" }
	noHTTP := func(c *config.TLSConfig) { c.EnableHTTP = false }
	noRPC := func(c *config.TLSConfig) { c.EnableRPC = false }
	all := []func(*config.TLSConfig){hostname, httpsClient, minVersion, ciphers}

	testCases := []struct {
		name                                  string
		requested, http, serverRPC, clientRPC *config.TLSConfig
		expected                              []string
	}{
		{
			name:      "nothing changed",
			requested: base(), http: base(), serverRPC: base(), clientRPC: base(),
		},
		{
			name:      "every option unapplied is named once",
			requested: base(all...), http: base(), serverRPC: base(), clientRPC: base(),
			expected: []string{"verify_server_hostname", "verify_https_client", "tls_min_version", "tls_cipher_suites"},
		},
		{
			name:      "every option applied everywhere",
			requested: base(all...), http: base(all...), serverRPC: base(all...), clientRPC: base(all...),
		},
		{
			name:      "HTTP does not use hostname verification",
			requested: base(hostname), http: base(), serverRPC: base(hostname),
		},
		{
			name:      "RPC does not use HTTPS client verification",
			requested: base(httpsClient), http: base(httpsClient), serverRPC: base(), clientRPC: base(),
		},
		{
			name:      "rebuilt server RPC leaves HTTP behind",
			requested: base(minVersion), http: base(), serverRPC: base(minVersion),
			expected: []string{"tls_min_version"},
		},
		{
			name:      "client RPC alone is behind",
			requested: base(hostname), http: base(), serverRPC: base(hostname), clientRPC: base(),
			expected: []string{"verify_server_hostname"},
		},
		{
			name:      "HTTP is ignored when tls.http is off",
			requested: base(noHTTP, httpsClient, ciphers), http: base(), serverRPC: base(ciphers),
		},
		{
			name:      "RPC is ignored when tls.rpc is off",
			requested: base(noRPC, hostname, ciphers), http: base(ciphers), serverRPC: base(), clientRPC: base(),
		},
		{
			name:      "empty minimum version is the default",
			requested: base(defaultVersion), http: base(), serverRPC: base(),
		},
		{
			name:      "unparsable minimum version is still reported",
			requested: base(func(c *config.TLSConfig) { c.TLSMinVersion = "nonsense" }), http: base(),
			expected: []string{"tls_min_version"},
		},
		{
			name:      "no surfaces",
			requested: base(all...),
		},
		{
			name: "no requested configuration",
			http: base(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			must.SliceEqOp(t, tc.expected, unappliedTLSOptions(tc.requested, tc.http, tc.serverRPC, tc.clientRPC))
		})
	}
}

// Not parallel: a reload closes a listener and binds the same port again, which
// another test agent's connection can take in between.
func TestCommand_handleReload_TLSWarnings(t *testing.T) {
	testdata, err := filepath.Abs("../../helper/tlsutil/testdata")
	must.NoError(t, err)

	type tlsBlock struct {
		cert        string
		upgradeMode bool
		extra       string
		logLevel    string
		clientOnly  bool
	}

	render := func(t *testing.T, path, dataDir string, b tlsBlock) {
		t.Helper()
		if b.cert == "" {
			b.cert = "regionFoo-client-nomad"
		}
		if b.logLevel == "" {
			b.logLevel = "DEBUG"
		}
		role := "server"
		if b.clientOnly {
			role = "client"
		}
		hcl := fmt.Sprintf(`
data_dir  = %q
log_level = %q

%s {
  enabled = true
}

tls {
  http             = true
  rpc              = true
  ca_file          = %q
  cert_file        = %q
  key_file         = %q
  rpc_upgrade_mode = %t
  %s
}
`,
			dataDir, b.logLevel, role,
			filepath.Join(testdata, "nomad-agent-ca.pem"),
			filepath.Join(testdata, b.cert+".pem"),
			filepath.Join(testdata, b.cert+"-key.pem"),
			b.upgradeMode, b.extra)
		must.NoError(t, os.WriteFile(path, []byte(hcl), 0o600))
	}

	testCases := []struct {
		name     string
		before   tlsBlock
		after    tlsBlock
		expected []string
	}{
		{name: "nothing changed"},
		{
			// The client's RPC connections are the only user of the option here
			name:     "client RPC alone is behind",
			before:   tlsBlock{clientOnly: true},
			after:    tlsBlock{clientOnly: true, extra: `verify_server_hostname = true`},
			expected: []string{"tls.verify_server_hostname"},
		},
		{
			name:     "hostname verification alone",
			after:    tlsBlock{extra: `verify_server_hostname = true`},
			expected: []string{"tls.verify_server_hostname"},
		},
		{
			name:     "HTTPS client verification alone",
			after:    tlsBlock{extra: `verify_https_client = true`},
			expected: []string{"tls.verify_https_client"},
		},
		{
			name:     "minimum version alone",
			after:    tlsBlock{extra: `tls_min_version = "tls11"`},
			expected: []string{"tls.tls_min_version"},
		},
		{
			name:     "cipher suites alone",
			after:    tlsBlock{extra: `tls_cipher_suites = "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384"`},
			expected: []string{"tls.tls_cipher_suites"},
		},
		{
			name:  "certificate change carries the option with it",
			after: tlsBlock{cert: "regionFoo-server-nomad", extra: `tls_min_version = "tls11"`},
		},
		{
			name:     "log level change does not apply the option",
			after:    tlsBlock{logLevel: "TRACE", extra: `tls_min_version = "tls11"`},
			expected: []string{"tls.tls_min_version"},
		},
		{
			name:     "upgrade mode rebuilds RPC but not HTTP",
			before:   tlsBlock{upgradeMode: true},
			after:    tlsBlock{extra: `tls_min_version = "tls11"`},
			expected: []string{"tls.tls_min_version"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "agent.hcl")
			render(t, path, dir, tc.before)
			start, err := LoadConfig(path)
			must.NoError(t, err)

			agent := NewTestAgent(t, t.Name(), func(c *Config) {
				c.LogLevel = "DEBUG"
				c.Client.Enabled = tc.before.clientOnly
				c.Server.Enabled = !tc.before.clientOnly
				c.TLSConfig = start.TLSConfig
			})
			defer agent.Shutdown()

			logs := &testlog.Buffer{}
			agent.Agent.logger.RegisterSink(hclog.NewSinkAdapter(&hclog.LoggerOptions{
				Level:  hclog.Warn,
				Output: logs,
			}))

			command := &Command{
				Version:       agent.Config.Version,
				Ui:            cli.NewMockUi(),
				args:          []string{"-config", path},
				agent:         agent.Agent,
				httpServers:   agent.Servers,
				httpTLSConfig: agent.Config.TLSConfig,
				logFilter:     LevelFilter(),
			}
			defer func() {
				for _, srv := range command.httpServers {
					srv.Shutdown()
				}
			}()

			render(t, path, dir, tc.after)

			// The warning is expected again on every reload until a restart
			var expected []string
			for range 2 {
				expected = append(expected, tc.expected...)
				command.handleReload()

				var warned []string
				for line := range strings.SplitSeq(logs.String(), "\n") {
					if _, option, ok := strings.Cut(line, "restart the agent to apply it: option="); ok {
						warned = append(warned, strings.TrimSpace(option))
					}
				}
				must.SliceEqOp(t, expected, warned)
			}
		})
	}
}

func TestCommand_setupAgent_HTTPTLSBaseline(t *testing.T) {
	ci.Parallel(t)

	testdata, err := filepath.Abs("../../helper/tlsutil/testdata")
	must.NoError(t, err)

	dir := t.TempDir()
	path := filepath.Join(dir, "agent.hcl")
	ports := ci.PortAllocator.Grab(3)

	must.NoError(t, os.WriteFile(path, fmt.Appendf(nil, `
data_dir             = %q
bind_addr            = "127.0.0.1"
disable_update_check = true

advertise {
  http = "127.0.0.1"
  rpc  = "127.0.0.1"
  serf = "127.0.0.1"
}

ports {
  http = %d
  rpc  = %d
  serf = %d
}

server {
  enabled = true
}

consul {
  auto_advertise   = false
  server_auto_join = false
  client_auto_join = false
}

tls {
  http      = true
  ca_file   = %q
  cert_file = %q
  key_file  = %q
}
`,
		dir, ports[0], ports[1], ports[2],
		filepath.Join(testdata, "nomad-agent-ca.pem"),
		filepath.Join(testdata, "regionFoo-client-nomad.pem"),
		filepath.Join(testdata, "regionFoo-client-nomad-key.pem"),
	), 0o600))

	command := &Command{
		Version: version.GetVersion(),
		Ui:      cli.NewMockUi(),
		args:    []string{"-config", path},
	}
	conf := command.readConfig()
	must.NotNil(t, conf)

	logger := testlog.HCLogger(t)
	must.NoError(t, command.setupAgent(conf, logger, io.Discard,
		metrics.NewInmemSink(10*time.Second, time.Minute)))
	defer func() {
		for _, srv := range command.httpServers {
			srv.Shutdown()
		}
		_ = command.agent.Shutdown()
	}()

	must.True(t, conf.TLSConfig.EnableHTTP)
	must.True(t, command.httpTLSConfig == conf.TLSConfig)
}
