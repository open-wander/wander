// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package client

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/config"
	"github.com/shoenig/test/must"
)

// A configuration reload rescans the host volume plugin directory at once,
// instead of waiting for the next periodic pass.
func TestFingerprintManager_ReloadRescansHostVolumePlugins(t *testing.T) {
	ci.Parallel(t)

	dir := t.TempDir()
	plugin := func(name, version string) {
		p := filepath.Join(dir, name)
		must.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\necho '{\"version\":\""+version+"\"}'\n"), 0o755))
	}
	plugin("alpha", "1.0")

	testClient, cleanup := TestClient(t, func(c *config.Config) {
		c.HostVolumePluginDir = dir
		c.Options = map[string]string{"fingerprint.allowlist": "plugins_host_volume"}
	})
	t.Cleanup(func() { must.NoError(t, cleanup()) })

	fm := NewFingerprintManager(
		testClient.config.PluginSingletonLoader,
		testClient.GetConfig,
		testClient.config.Node,
		testClient.shutdownCh,
		testClient.updateNodeFromFingerprint,
		testClient.logger,
	)
	must.NoError(t, fm.Run())
	attrs := func() map[string]string { return testClient.Node().Attributes }
	must.Eq(t, "1.0", attrs()["plugins.host_volume.version.alpha"])
	must.MapNotContainsKey(t, attrs(), "plugins.host_volume.version.beta")

	plugin("beta", "2.0")
	must.NoError(t, os.Remove(filepath.Join(dir, "alpha")))
	fm.Reload()

	must.Eq(t, "2.0", attrs()["plugins.host_volume.version.beta"])
	must.MapNotContainsKey(t, attrs(), "plugins.host_volume.version.alpha")
}
