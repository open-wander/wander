// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/logutils"
	"github.com/mitchellh/cli"
	"github.com/shoenig/test/must"
)

// TestCommand_handleReload_Admission covers the order a reload applies things
// in. The admission controllers are the only part of it that can fail on
// another process, and a server left running half of an admission policy is
// worse than one still running the old one whole, so a controller that cannot
// be started stops the reload before it has changed anything else. The log
// level stands in for that "anything else": it is the first thing a reload
// would otherwise change.
func TestCommand_handleReload_Admission(t *testing.T) {
	// Not parallel: a test agent with a server in it is not cheap, and this
	// starts two.
	pluginDir := t.TempDir()
	plugin := filepath.Join(pluginDir, "controller")
	// Never executed: the checksum below does not match it, and the server
	// refuses to run a plugin it cannot verify.
	must.NoError(t, os.WriteFile(plugin, []byte("not a plugin"), 0o700))

	// Whatever the file hashes to, it is not this.
	const wrongSum = "ee11ee11ee11ee11ee11ee11ee11ee11ee11ee11ee11ee11ee11ee11ee11ee11"

	cases := []struct {
		name  string
		sha   string
		level string
	}{
		{name: "a controller that cannot be started", sha: wrongSum, level: "DEBUG"},
		{name: "no controller at all", level: "ERROR"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agent := NewTestAgent(t, t.Name(), func(c *Config) {
				c.LogLevel = "DEBUG"
				c.Server.Enabled = true
				c.Client.Enabled = false
			})
			defer agent.Shutdown()

			dir := t.TempDir()
			path := filepath.Join(dir, "agent.hcl")
			admission := ""
			if tc.sha != "" {
				admission = fmt.Sprintf(`
  admission {
    plugin_dir = %q

    controller "one" {
      plugin = "controller"
      sha256 = %q
    }
  }
`, pluginDir, tc.sha)
			}
			must.NoError(t, os.WriteFile(path, fmt.Appendf(nil, `
data_dir  = %q
log_level = "ERROR"

server {
  enabled = true
%s}
`, dir, admission), 0o600))

			command := &Command{
				Version:     agent.Config.Version,
				Ui:          cli.NewMockUi(),
				args:        []string{"-config", path},
				agent:       agent.Agent,
				httpServers: agent.Servers,
				logFilter:   LevelFilter(),
			}
			command.logFilter.MinLevel = logutils.LogLevel("DEBUG")

			command.handleReload()

			must.Eq(t, logutils.LogLevel(tc.level), command.logFilter.MinLevel)
		})
	}
}
