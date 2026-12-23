// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Executable Plugin Fingerprint Helpers
//
// Project: Wander
//
// Pieces shared by the fingerprinters that advertise executable plugins: one
// warning per broken plugin, a bounded pool of plugin runs, and removal of the
// node attributes of plugins that are gone.
// -------------------------------------------------------------------------------

package fingerprint

import (
	"sync"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/client/execplugin"
)

// pluginDiagnostics remembers the last reason each plugin was excluded for,
// so that a plugin that stays broken is logged at warning level once and not
// on every fingerprint pass.
type pluginDiagnostics struct {
	logger hclog.Logger
	msg    string
	mu     sync.Mutex
	last   map[string]string
}

// newPluginDiagnostics returns diagnostics that log msg, such as "host
// volume plugin excluded", with the plugin and the reason.
func newPluginDiagnostics(logger hclog.Logger, msg string) *pluginDiagnostics {
	return &pluginDiagnostics{logger: logger, msg: msg, last: map[string]string{}}
}

// log writes d at warning level unless the plugin was excluded for the same
// reason on the previous pass. An unsupported platform is expected on every
// such client, so it is never a warning.
func (p *pluginDiagnostics) log(d execplugin.Diagnostic) {
	p.mu.Lock()
	prev := p.last[d.ID]
	p.mu.Unlock()
	if prev == d.Reason || d.Reason == execplugin.ReasonUnsupportedOS {
		p.logger.Debug(p.msg, "plugin", d.ID, "reason", d.Reason)
		return
	}
	p.logger.Warn(p.msg, "plugin", d.ID, "reason", d.Reason, "detail", d.Detail)
}

// remember keeps the reasons of the pass that just ended, keyed by plugin.
// A plugin that is not in seen is logged at warning level if it breaks again.
func (p *pluginDiagnostics) remember(seen map[string]string) {
	p.mu.Lock()
	p.last = seen
	p.mu.Unlock()
}

// reset forgets every reason, so that a plugin still excluded after a
// configuration reload is logged at warning level again.
func (p *pluginDiagnostics) reset() {
	p.remember(map[string]string{})
}

// runPlugins calls run once for each of n plugins, at most workers at a
// time, and returns when every call has returned.
func runPlugins(n, workers int, run func(i int)) {
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, n) {
		wg.Go(func() {
			for i := range jobs {
				run(i)
			}
		})
	}
	for i := range n {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

// removeStaleAttributes removes every node attribute that match accepts and
// keep does not hold. It works from the node's current attributes, so it is
// correct after a client restart and needs no state of its own.
func removeStaleAttributes(req *FingerprintRequest, resp *FingerprintResponse, match func(string) bool, keep map[string]string) {
	if req.Node == nil {
		return
	}
	for k := range req.Node.Attributes {
		if _, ok := keep[k]; match(k) && !ok {
			resp.RemoveAttribute(k)
		}
	}
}
