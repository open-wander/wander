// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/shoenig/test/must"
)

// parseAgentConfig writes body to a file and parses it as the agent would.
func parseAgentConfig(t *testing.T, name, body string) (*Config, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	must.NoError(t, os.WriteFile(file, []byte(body), 0o600))
	return ParseConfigFile(file)
}

const twoControllers = `
server {
  admission {
    plugin_dir    = "/opt/wander/admission"
    total_timeout = "15s"

    controller "nacp" {
      plugin           = "nacp"
      sha256           = "c47d18f2c47d18f2c47d18f2c47d18f2c47d18f2c47d18f2c47d18f2c47d18f2"
      timeout          = "3s"
      startup_timeout  = "20s"
      failure_policy   = "ignore"
      skip_namespaces  = ["ops", "system"]
      max_message_size = "8MB"
      user             = "wander-admission"
      env              = { NACP_CONFIG = "/etc/nacp/nacp.hcl" }
    }

    controller "images" {
      plugin = "image-check"
      sha256 = "0000000000000000000000000000000000000000000000000000000000000001"
    }
  }
}
`

// TestConfig_ParseAdmission parses the block an operator writes and checks
// that the controllers keep their file order, which is the pipeline order.
func TestConfig_ParseAdmission(t *testing.T) {
	ci.Parallel(t)

	c, err := parseAgentConfig(t, "agent.hcl", twoControllers)
	must.NoError(t, err)
	must.NotNil(t, c.Server.Admission)

	adm := c.Server.Admission
	must.Eq(t, "/opt/wander/admission", adm.PluginDir)
	must.SliceLen(t, 2, adm.Controllers)
	must.Eq(t, "nacp", adm.Controllers[0].Name)
	must.Eq(t, "images", adm.Controllers[1].Name)

	must.NoError(t, adm.Canonicalize())
	must.Eq(t, 15*time.Second, adm.TotalTimeout)

	nacp := adm.Controllers[0]
	must.Eq(t, "nacp", nacp.Plugin)
	must.Eq(t, 3*time.Second, nacp.Timeout)
	must.Eq(t, 20*time.Second, nacp.StartupTimeout)
	must.Eq(t, config.AdmissionFailurePolicyIgnore, nacp.FailurePolicy)
	must.Eq(t, []string{"ops", "system"}, nacp.SkipNamespaces)
	must.Eq(t, 8*1000*1000, nacp.MaxMessageSize)
	must.Eq(t, "wander-admission", nacp.User)
	must.Eq(t, map[string]string{"NACP_CONFIG": "/etc/nacp/nacp.hcl"}, nacp.Env)

	// The second controller takes every default.
	images := adm.Controllers[1]
	must.Eq(t, config.DefaultAdmissionTimeout, images.Timeout)
	must.Eq(t, config.DefaultAdmissionStartupTimeout, images.StartupTimeout)
	must.Eq(t, config.AdmissionFailurePolicyFail, images.FailurePolicy)
	must.Eq(t, config.DefaultAdmissionMaxMessageSize, images.MaxMessageSize)
	must.SliceEmpty(t, images.SkipNamespaces)

	warnings, err := adm.Validate()
	must.NoError(t, err)
	must.SliceEmpty(t, warnings)
}

// TestConfig_ParseAdmission_UnknownKeys checks that a typo in the block or in
// a controller stops the agent rather than being silently ignored. The
// admission block's own keys are caught while parsing; a controller's are
// caught by validation, because the parser's unused-key check does not descend
// into a list of blocks.
func TestConfig_ParseAdmission_UnknownKeys(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown key in the admission block",
			body: `server { admission { plugn_dir = "/opt" } }`,
			want: "plugn_dir",
		},
		{
			name: "unknown key in a controller",
			body: `server { admission { plugin_dir = "/opt" controller "a" { plugin = "a" shaw256 = "x" } } }`,
			want: "shaw256",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			c, err := parseAgentConfig(t, "agent.hcl", tc.body)
			if err != nil {
				must.ErrorContains(t, err, tc.want)
				return
			}
			must.NoError(t, c.Server.Admission.Canonicalize())
			_, err = c.Server.Admission.Validate()
			must.ErrorContains(t, err, tc.want)
		})
	}
}

// TestConfig_ParseAdmission_NoBlock checks that a server that configures no
// admission block has none, so nothing about admission changes for it.
func TestConfig_ParseAdmission_NoBlock(t *testing.T) {
	ci.Parallel(t)

	c, err := parseAgentConfig(t, "agent.hcl", `server { enabled = true }`)
	must.NoError(t, err)
	must.Nil(t, c.Server.Admission)
	must.False(t, c.Server.Admission.Enabled())
	must.Eq(t, "", c.Server.Admission.Fingerprint())
}

// TestConfig_ParseAdmission_EmptyBlock checks that an admission block with no
// controller configures none, which an operator leaves behind after removing
// the last one.
func TestConfig_ParseAdmission_EmptyBlock(t *testing.T) {
	ci.Parallel(t)

	c, err := parseAgentConfig(t, "agent.hcl", `server { admission { plugin_dir = "/opt/wander/admission" } }`)
	must.NoError(t, err)
	must.NotNil(t, c.Server.Admission)
	must.False(t, c.Server.Admission.Enabled())

	must.NoError(t, c.Server.Admission.Canonicalize())
	warnings, err := c.Server.Admission.Validate()
	must.NoError(t, err)
	must.SliceEmpty(t, warnings)
}

// TestConfig_MergeAdmission checks that several -config files append their
// controllers in file order, as the agent documents, and that a name in two
// files is refused.
func TestConfig_MergeAdmission(t *testing.T) {
	ci.Parallel(t)

	first := `
server {
  admission {
    plugin_dir = "/opt/wander/admission"
    controller "first" {
      plugin = "first"
      sha256 = "0000000000000000000000000000000000000000000000000000000000000001"
    }
  }
}
`
	second := `
server {
  admission {
    controller "second" {
      plugin = "second"
      sha256 = "0000000000000000000000000000000000000000000000000000000000000002"
    }
  }
}
`

	a, err := parseAgentConfig(t, "a.hcl", first)
	must.NoError(t, err)
	b, err := parseAgentConfig(t, "b.hcl", second)
	must.NoError(t, err)

	merged := a.Merge(b)
	must.SliceLen(t, 2, merged.Server.Admission.Controllers)
	must.Eq(t, "first", merged.Server.Admission.Controllers[0].Name)
	must.Eq(t, "second", merged.Server.Admission.Controllers[1].Name)
	must.Eq(t, "/opt/wander/admission", merged.Server.Admission.PluginDir)

	must.NoError(t, merged.Server.Admission.Canonicalize())
	_, err = merged.Server.Admission.Validate()
	must.NoError(t, err)

	// The same name in two files is a configuration error, not a silent
	// replacement of one controller by another.
	clash := a.Merge(a)
	must.NoError(t, clash.Server.Admission.Canonicalize())
	_, err = clash.Server.Admission.Validate()
	must.ErrorContains(t, err, `admission controller "first": configured more than once`)
}

// TestConfig_MergeAdmission_IntoNone checks that a file with no admission
// block does not drop the controllers an earlier file configured.
func TestConfig_MergeAdmission_IntoNone(t *testing.T) {
	ci.Parallel(t)

	withControllers, err := parseAgentConfig(t, "a.hcl", twoControllers)
	must.NoError(t, err)
	without, err := parseAgentConfig(t, "b.hcl", `server { enabled = true }`)
	must.NoError(t, err)

	must.SliceLen(t, 2, withControllers.Merge(without).Server.Admission.Controllers)
	must.SliceLen(t, 2, without.Merge(withControllers).Server.Admission.Controllers)
}

// TestConfig_ParseAdmission_JSON checks the JSON form of the block, which the
// agent accepts alongside HCL.
func TestConfig_ParseAdmission_JSON(t *testing.T) {
	ci.Parallel(t)

	body := `{
  "server": [{
    "admission": [{
      "plugin_dir": "/opt/wander/admission",
      "controller": [{
        "nacp": [{
          "plugin": "nacp",
          "sha256": "0000000000000000000000000000000000000000000000000000000000000001"
        }]
      }]
    }]
  }]
}`

	c, err := parseAgentConfig(t, "agent.json", body)
	must.NoError(t, err)
	must.NotNil(t, c.Server.Admission)
	must.SliceLen(t, 1, c.Server.Admission.Controllers)
	must.Eq(t, "nacp", c.Server.Admission.Controllers[0].Name)
	must.Eq(t, "nacp", c.Server.Admission.Controllers[0].Plugin)
}

// TestConfig_AdmissionReachesTheServer checks that a server that configures no
// controller is given none and publishes no fingerprint, so a peer can tell it
// apart from one that disagrees, and that a server that does configure one
// refuses to start while the pipeline that calls controllers is not in place.
// The refusal goes away with the pipeline; enforcing nothing while the
// operator believes their rules are running would be worse.
func TestConfig_AdmissionReachesTheServer(t *testing.T) {
	ci.Parallel(t)

	noneConfig := DevConfig(nil)
	must.NoError(t, noneConfig.normalizeAddrs())
	serverConfig, err := convertServerConfig(noneConfig)
	must.NoError(t, err)
	must.False(t, serverConfig.AdmissionConfig.Enabled())
	must.Eq(t, "", serverConfig.AdmissionConfig.GossipFingerprint())

	agentConfig := DevConfig(nil)
	must.NoError(t, agentConfig.normalizeAddrs())
	parsed, err := parseAgentConfig(t, "agent.hcl", twoControllers)
	must.NoError(t, err)
	agentConfig.Server.Admission = parsed.Server.Admission

	_, err = convertServerConfig(agentConfig)
	must.ErrorContains(t, err, "cannot run them yet")

	// The block itself is parsed, canonicalised and fingerprinted, which is
	// what the pipeline will be given.
	admission := parsed.Server.Admission
	must.NoError(t, admission.Canonicalize())
	must.True(t, admission.Enabled())
	must.SliceLen(t, 2, admission.Controllers)
	must.Eq(t, 15*time.Second, admission.TotalTimeout)
	must.Eq(t, config.DefaultAdmissionTimeout, admission.Controllers[1].Timeout)
	// The tag peers compare is a prefix of the published fingerprint, which
	// covers the names of the variables in env but not their values. The
	// fingerprint that does cover the values is for deciding what a reload has
	// to restart and never leaves the server.
	must.StrHasPrefix(t, admission.GossipFingerprint(), admission.PublishedFingerprint())
	must.NotEq(t, admission.PublishedFingerprint(), admission.Fingerprint())
}

// TestConfig_AdmissionInvalidStopsTheServer checks that a configuration error
// stops the server being built rather than leaving one that enforces different
// rules from its peers.
func TestConfig_AdmissionInvalidStopsTheServer(t *testing.T) {
	ci.Parallel(t)

	agentConfig := DevConfig(nil)
	must.NoError(t, agentConfig.normalizeAddrs())
	agentConfig.Server.Admission = &config.AdmissionConfig{
		PluginDir: "/opt/wander/admission",
		Controllers: []*config.AdmissionControllerConfig{{
			Name:   "nacp",
			Plugin: "nacp",
			// No checksum, so the server has nothing to compare the binary
			// it is about to run against.
		}},
	}

	_, err := convertServerConfig(agentConfig)
	must.ErrorContains(t, err, "sha256 is required")
}
