// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package fingerprint

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/client/hostvolume"
)

const (
	// hostVolumePluginAttribute is the node attribute prefix under which a
	// healthy dynamic host volume plugin is advertised, as
	// plugins.host_volume.version.<id> = <version>. Absence means the
	// plugin is unhealthy or not installed.
	hostVolumePluginAttribute = "plugins.host_volume.version."

	// hostVolumePluginPeriod is how often plugin health is re-checked.
	hostVolumePluginPeriod = time.Minute

	// hostVolumePluginWorkers bounds how many plugins run concurrently in
	// one pass. With hostvolume.MaxCandidates plugins and the default
	// timeout the worst case pass takes MaxCandidates/workers timeouts.
	hostVolumePluginWorkers = 4
)

// PluginsHostVolumeFingerprint advertises the healthy dynamic host volume
// plugins found in the client's host volume plugin directory.
type PluginsHostVolumeFingerprint struct {
	lister      hostvolume.Lister
	runner      hostvolume.Runner
	diagnostics *pluginDiagnostics
}

func NewPluginsHostVolumeFingerprint(logger hclog.Logger) Fingerprint {
	return &PluginsHostVolumeFingerprint{
		lister:      os.ReadDir,
		diagnostics: newPluginDiagnostics(logger.Named("host_volume_plugins"), "host volume plugin excluded"),
	}
}

// Reload makes a client configuration reload rescan the plugin directory at
// once, instead of on the next periodic pass. The remembered diagnostics are
// cleared, so a plugin that is still excluded after the reload is logged at
// warning level again.
func (f *PluginsHostVolumeFingerprint) Reload() {
	f.diagnostics.reset()
}

// Periodic makes plugin health changes visible on the next pass.
func (f *PluginsHostVolumeFingerprint) Periodic() (bool, time.Duration) {
	return true, hostVolumePluginPeriod
}

// Fingerprint never returns an error: plugin, directory and listing problems
// are logged as bounded diagnostics, because an error from a periodic
// fingerprinter stops it from running again.
func (f *PluginsHostVolumeFingerprint) Fingerprint(req *FingerprintRequest, resp *FingerprintResponse) error {
	pluginDir, volumesDir := "", ""
	if req.Config != nil {
		pluginDir, volumesDir = req.Config.HostVolumePluginDir, req.Config.HostVolumesDir
	}
	builtin := volumesDir != "" && hostvolume.BuiltinSupported()
	resp.Detected = pluginDir != "" || builtin

	var cands []hostvolume.Candidate
	seen := map[string]string{}
	if pluginDir != "" {
		var diags []hostvolume.Diagnostic
		cands, diags = hostvolume.DiscoverWith(pluginDir, f.lister)
		for _, d := range diags {
			seen[d.ID] = d.Reason
			f.diagnostics.log(d)
		}
	}

	results := make([]hostvolume.Result, len(cands))
	runPlugins(len(cands), hostVolumePluginWorkers, func(i int) {
		results[i] = f.runner.Fingerprint(context.Background(), cands[i])
	})

	healthy := map[string]string{}
	// The built-in plugin is in-process, so it is healthy whenever the
	// managed volumes directory is configured. An external file named mkdir
	// is excluded in discovery and never reaches here.
	if builtin {
		k := hostVolumePluginAttribute + hostvolume.BuiltinMkdirID
		healthy[k] = hostvolume.BuiltinMkdirVersion
		resp.AddAttribute(k, hostvolume.BuiltinMkdirVersion)
	}
	for _, r := range results {
		if r.Healthy {
			healthy[hostVolumePluginAttribute+r.ID] = r.Version
			resp.AddAttribute(hostVolumePluginAttribute+r.ID, r.Version)
			continue
		}
		if r.Diag != nil {
			seen[r.ID] = r.Diag.Reason
			f.diagnostics.log(*r.Diag)
		}
	}

	unhealthy := len(seen)
	hostvolume.PublishPluginHealth(len(healthy), unhealthy)

	removeStaleAttributes(req, resp, func(k string) bool {
		return strings.HasPrefix(k, hostVolumePluginAttribute)
	}, healthy)
	f.diagnostics.remember(seen)
	return nil
}
