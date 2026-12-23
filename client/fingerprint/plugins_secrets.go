// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secrets Provider Fingerprint
//
// Project: Wander
//
// Advertises the secrets providers a client can fetch from, so that a task
// using a provider is only placed on a client that has it. The built-in nomad
// and vault providers are always advertised, whether or not the client has a
// vault block. Plugins in the secrets plugin directory are advertised with
// the version they report, checked when the client starts and when its
// configuration is reloaded, never on a timer.
// -------------------------------------------------------------------------------

package fingerprint

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/client/execplugin"
	"github.com/open-wander/wander/client/secretsplugin"
	"github.com/open-wander/wander/nomad/structs"
)

// secretsProviderAttribute is the node attribute that advertises a provider.
// The server adds a group constraint on it for each provider a job uses.
const secretsProviderAttribute = "plugins.secrets.%s.version"

// builtinSecretsProviderVersion is the version the built-in providers report,
// the same as Nomad 2.1.1's.
const builtinSecretsProviderVersion = "1.0.0"

// secretsPluginWorkers bounds how many plugins are fingerprinted at once.
const secretsPluginWorkers = 4

// PluginsSecretsFingerprint advertises each secrets provider the client can
// fetch from.
type PluginsSecretsFingerprint struct {
	StaticFingerprinter
	lister      execplugin.Lister
	runner      secretsplugin.Runner
	diagnostics *pluginDiagnostics
}

// NewPluginsSecretsFingerprint returns the secrets provider fingerprinter,
// which lists the plugin directory with os.ReadDir.
func NewPluginsSecretsFingerprint(logger hclog.Logger) Fingerprint {
	return &PluginsSecretsFingerprint{
		lister:      os.ReadDir,
		diagnostics: newPluginDiagnostics(logger.Named("secrets_plugins"), "secrets plugin excluded"),
	}
}

// Reload forgets the remembered diagnostics before the fingerprint manager
// fingerprints again, so a plugin still excluded is logged at warning level.
func (f *PluginsSecretsFingerprint) Reload() {
	f.diagnostics.reset()
}

// Fingerprint advertises the built-in providers and every plugin that reports
// a valid version. The built-in providers need no check, since a fetch that
// cannot reach its store waits rather than fails. The attributes of plugins
// that are gone or broken are removed.
func (f *PluginsSecretsFingerprint) Fingerprint(req *FingerprintRequest, resp *FingerprintResponse) error {
	keep := map[string]string{}
	advertise := func(provider, version string) {
		k := fmt.Sprintf(secretsProviderAttribute, provider)
		keep[k] = version
		resp.AddAttribute(k, version)
	}
	for _, provider := range []string{structs.SecretProviderNomad, structs.SecretProviderVault} {
		advertise(provider, builtinSecretsProviderVersion)
	}

	dir := ""
	if req.Config != nil && req.Config.CommonPluginDir != "" {
		dir = config.SecretsPluginDir(req.Config.CommonPluginDir)
	}
	cands, diags := secretsplugin.Discover(dir, f.lister)
	versions := make([]string, len(cands))
	failures := make([]*execplugin.Diagnostic, len(cands))
	runPlugins(len(cands), secretsPluginWorkers, func(i int) {
		versions[i], failures[i] = f.runner.Fingerprint(context.Background(), cands[i])
	})
	for i, c := range cands {
		if failures[i] != nil {
			diags = append(diags, *failures[i])
			continue
		}
		advertise(c.ID, versions[i])
	}

	seen := map[string]string{}
	for _, d := range diags {
		seen[d.ID] = d.Reason
		f.diagnostics.log(d)
	}
	removeStaleAttributes(req, resp, isSecretsProviderAttribute, keep)
	f.diagnostics.remember(seen)
	resp.Detected = true
	return nil
}

// isSecretsProviderAttribute reports whether a node attribute advertises a
// secrets provider.
func isSecretsProviderAttribute(k string) bool {
	return strings.HasPrefix(k, "plugins.secrets.") && strings.HasSuffix(k, ".version")
}
