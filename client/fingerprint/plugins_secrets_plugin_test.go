// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package fingerprint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

var _ ReloadableFingerprint = &PluginsSecretsFingerprint{}

// secretsPluginDir returns a common plugin directory whose secrets directory
// holds the given plugin scripts, each with its mode.
func secretsPluginDir(t *testing.T, plugins map[string]os.FileMode) string {
	t.Helper()
	common := t.TempDir()
	dir := config.SecretsPluginDir(common)
	must.NoError(t, os.Mkdir(dir, 0o755))
	for name, mode := range plugins {
		body := `echo '{"type": "secrets", "version": "1.2.3"}'`
		if name == "untyped" {
			body = `echo '{"version": "1.2.3"}'`
		}
		p := filepath.Join(dir, name)
		must.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), mode))
		must.NoError(t, os.Chmod(p, mode))
	}
	return common
}

func TestPluginsSecretsFingerprint_Plugins(t *testing.T) {
	ci.Parallel(t)
	common := secretsPluginDir(t, map[string]os.FileMode{
		"good":    0o755,
		"dot.ted": 0o755,
		"untyped": 0o755,
		"shared":  0o775,
		"vault":   0o755,
	})
	node := &structs.Node{Attributes: map[string]string{
		"plugins.secrets.gone.version":     "1.0.0",
		"plugins.secrets.nomad.version":    "1.0.0",
		"plugins.secrets.untyped.version":  "1.2.3",
		"plugins.host_volume.version.mine": "1.0.0",
	}}

	f := NewPluginsSecretsFingerprint(testlog.HCLogger(t)).(*PluginsSecretsFingerprint)
	var resp FingerprintResponse
	must.NoError(t, f.Fingerprint(&FingerprintRequest{Config: &config.Config{CommonPluginDir: common}, Node: node}, &resp))
	must.True(t, resp.Detected)
	must.Eq(t, map[string]string{
		"plugins.secrets.nomad.version":   "1.0.0",
		"plugins.secrets.vault.version":   "1.0.0",
		"plugins.secrets.good.version":    "1.2.3",
		"plugins.secrets.dot.ted.version": "1.2.3",
		"plugins.secrets.gone.version":    "",
		"plugins.secrets.untyped.version": "",
	}, resp.Attributes)
	must.Eq(t, map[string]string{
		"shared":  "writable_by_others",
		"untyped": "invalid_type",
		"vault":   "reserved_id",
	}, f.diagnostics.last)

	f.Reload()
	must.MapEmpty(t, f.diagnostics.last)
}

func TestPluginsSecretsFingerprint_NoPluginDir(t *testing.T) {
	ci.Parallel(t)

	cases := map[string]*config.Config{
		"unset":   {},
		"missing": {CommonPluginDir: filepath.Join(t.TempDir(), "none")},
		"empty":   {CommonPluginDir: secretsPluginDir(t, nil)},
	}
	for name, conf := range cases {
		t.Run(name, func(t *testing.T) {
			f := NewPluginsSecretsFingerprint(testlog.HCLogger(t))
			var resp FingerprintResponse
			must.NoError(t, f.Fingerprint(&FingerprintRequest{Config: conf, Node: &structs.Node{}}, &resp))
			must.Eq(t, map[string]string{
				"plugins.secrets.nomad.version": "1.0.0",
				"plugins.secrets.vault.version": "1.0.0",
			}, resp.Attributes)
		})
	}
}

func TestPluginsSecretsFingerprint_NotPeriodic(t *testing.T) {
	ci.Parallel(t)
	periodic, _ := NewPluginsSecretsFingerprint(testlog.HCLogger(t)).Periodic()
	must.False(t, periodic)
}
