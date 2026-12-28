// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Controller Manager
//
// Project: Wander
//
// Runs the external admission controllers an operator configured, on every
// server in the region rather than only the leader, so that a submission
// forwarded to any server passes the same controllers.
// -------------------------------------------------------------------------------

package admission

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	hclog "github.com/hashicorp/go-hclog"

	"github.com/open-wander/wander/nomad/structs/config"
)

// runtimeDirName is the directory under the data directory holding the
// server's own verified copies of the plugin binaries. It is emptied at start:
// a copy outlives only the process that made it.
const runtimeDirName = "admission"

// ManagerConfig is what a manager needs from the server.
type ManagerConfig struct {
	// Logger is the server logger. Everything a controller says reaches it
	// rate limited and length capped, under the controller's name.
	Logger hclog.Logger

	// Admission is the configured admission block. A nil or empty block means
	// the manager does nothing at all.
	Admission *config.AdmissionConfig

	// DataDir is the server's data directory, under which the manager keeps
	// its copies of the plugin binaries.
	DataDir string
}

// Manager owns the configured controllers and the processes behind them.
type Manager struct {
	logger     hclog.Logger
	runtimeDir string

	// ctx lives as long as the manager does, and is the parent of every
	// controller's. Shutdown cancels it.
	ctx    context.Context
	cancel context.CancelFunc

	mu          sync.RWMutex
	cfg         *config.AdmissionConfig
	controllers []*Controller
	started     bool
	stopped     bool
}

// NewManager returns a manager for the configured controllers. It starts
// nothing: Start does that, so that a server can fail cleanly on a
// configuration problem before it is serving anything.
func NewManager(mcfg ManagerConfig) (*Manager, error) {
	logger := mcfg.Logger
	if logger == nil {
		logger = hclog.NewNullLogger()
	}
	cfg := mcfg.Admission.Copy()
	if cfg == nil {
		cfg = config.DefaultAdmissionConfig()
	}

	m := &Manager{
		logger: logger.Named("admission"),
		cfg:    cfg,
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	// The path is worked out even with no controller configured, because a
	// reload can add one.
	if mcfg.DataDir != "" {
		m.runtimeDir = filepath.Join(mcfg.DataDir, runtimeDirName)
	}
	if cfg.Enabled() && m.runtimeDir == "" {
		return nil, errors.New("admission controllers need a data_dir to keep their verified " +
			"copies of the plugin binaries in")
	}
	return m, nil
}

// Enabled reports whether any controller is configured. Nothing in the
// admission path does any work when it is false.
func (m *Manager) Enabled() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.controllers) > 0 || m.cfg.Enabled()
}

// Controllers returns the configured controllers in the order their blocks
// appear in the configuration, which is the order the pipeline calls them in.
func (m *Manager) Controllers() []*Controller {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Controller, len(m.controllers))
	copy(out, m.controllers)
	return out
}

// Fingerprint is the fingerprint of the configuration in force. It covers the
// values in a controller's env and therefore never leaves the server: it is
// what a reload compares. Use PublishedFingerprint for anything a peer or a
// record reader sees.
func (m *Manager) Fingerprint() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Fingerprint()
}

// PublishedFingerprint is the digest of the configuration in force with the
// names of the env variables but not their values, which is what may be stored
// beside a job or shown to a peer.
func (m *Manager) PublishedFingerprint() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.PublishedFingerprint()
}

// GossipFingerprint is the short form of PublishedFingerprint put in a serf
// tag.
func (m *Manager) GossipFingerprint() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.GossipFingerprint()
}

// Start launches every configured controller. A controller that cannot be
// started is a configuration error: the server does not come up admitting
// nothing when the operator asked for a rule.
func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.started {
		return errors.New("the admission controller manager is already started")
	}
	m.started = true
	if !m.cfg.Enabled() {
		return nil
	}

	if err := clearRuntimeDir(m.runtimeDir); err != nil {
		return fmt.Errorf("cannot clear the admission runtime directory %s: %w", m.runtimeDir, err)
	}

	started := make([]*Controller, 0, len(m.cfg.Controllers))
	for _, ccfg := range m.cfg.Controllers {
		c := newController(m.ctx, ccfg, m.cfg.PluginDir, m.runtimeDir, m.logger)
		if err := c.start(); err != nil {
			for _, up := range started {
				up.stop()
			}
			return fmt.Errorf("admission controller %q: %w", ccfg.Name, err)
		}
		started = append(started, c)
	}

	for _, c := range started {
		c.wg.Add(1)
		go c.supervise()
	}
	m.controllers = started
	m.logger.Info("started admission controllers",
		"controllers", len(started), "fingerprint", m.cfg.GossipFingerprint())
	return nil
}

// Reload applies a new admission configuration.
//
// Nothing changes unless the whole new configuration can be applied: a
// controller that has to be restarted is started before the one it replaces is
// stopped, and a failure anywhere leaves the server running exactly what it was
// running before. Half an admission policy is worse than the old one.
func (m *Manager) Reload(newCfg *config.AdmissionConfig) error {
	next := newCfg.Copy()
	if next == nil {
		next = config.DefaultAdmissionConfig()
	}
	if err := next.Canonicalize(); err != nil {
		return err
	}
	warnings, err := next.Validate()
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		m.logger.Warn("the new admission configuration is questionable", "warning", warning)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stopped {
		return errors.New("the admission controller manager is shut down")
	}
	if !m.started {
		// Nothing is running yet, so there is nothing to reconcile.
		m.cfg = next
		return nil
	}
	if next.Enabled() && m.runtimeDir == "" {
		return errors.New("admission controllers need a data_dir to keep their verified " +
			"copies of the plugin binaries in")
	}
	if next.PluginDir == m.cfg.PluginDir && next.Fingerprint() == m.cfg.Fingerprint() {
		// A reload for TLS or Vault does not disturb admission at all. The
		// plugin directory is compared separately because it is deliberately
		// not part of the fingerprint: the same controller installed under two
		// paths enforces the same rules, but a server still has to restage its
		// binary from the new one.
		return nil
	}

	existing := make(map[string]*Controller, len(m.controllers))
	for _, c := range m.controllers {
		existing[c.Name()] = c
	}

	// Everything that has to start is started first, into a staging list, so a
	// failure can be undone without having touched what is running.
	type change struct {
		controller *Controller
		config     *config.AdmissionControllerConfig
		instance   *instance
		isNew      bool

		// inPlace is a controller whose process stays as it is because only
		// the settings that take effect per call changed. It is held with the
		// rest so that its new settings are stored when the whole
		// configuration is applied and not before: a controller must never
		// answer by a configuration the reload went on to reject.
		inPlace bool
	}
	var (
		changes []*change
		order   = make([]*Controller, 0, len(next.Controllers))
		failure error
	)
	for _, ccfg := range next.Controllers {
		current, ok := existing[ccfg.Name]
		if !ok {
			c := newController(m.ctx, ccfg, next.PluginDir, m.runtimeDir, m.logger)
			changes = append(changes, &change{controller: c, config: ccfg, isNew: true})
			order = append(order, c)
			continue
		}
		order = append(order, current)
		if !current.Config().NeedsRestart(ccfg) && next.PluginDir == current.currentPluginDir() {
			// Only settings that take effect per call changed.
			changes = append(changes, &change{controller: current, config: ccfg, inPlace: true})
			continue
		}
		changes = append(changes, &change{controller: current, config: ccfg})
	}

	for _, ch := range changes {
		if ch.inPlace {
			continue
		}
		ch.controller.setPluginDir(next.PluginDir)
		inst, err := ch.controller.launch(ch.config)
		if err != nil {
			failure = fmt.Errorf("admission controller %q: %w", ch.config.Name, err)
			break
		}
		ch.instance = inst
	}

	if failure != nil {
		for _, ch := range changes {
			if ch.instance != nil {
				stopInstance(ch.instance, 0)
			}
			if !ch.isNew && !ch.inPlace {
				ch.controller.setPluginDir(m.cfg.PluginDir)
			}
		}
		m.logger.Error("the admission configuration was not applied; the server keeps the "+
			"controllers it was running", "error", failure)
		return failure
	}

	// From here nothing can fail, so the new configuration is applied whole.
	for _, ch := range changes {
		ch.controller.cfg.Store(ch.config)
		if ch.inPlace {
			continue
		}
		if ch.isNew {
			ch.controller.adopt(ch.instance)
			ch.controller.wg.Add(1)
			go ch.controller.supervise()
			continue
		}
		ch.controller.replaceInstance(ch.instance)
	}

	kept := make(map[string]bool, len(order))
	for _, c := range order {
		kept[c.Name()] = true
	}
	for _, c := range m.controllers {
		if !kept[c.Name()] {
			c.logger.Info("the admission controller is no longer configured; stopping it")
			go c.stop()
		}
	}

	m.cfg = next
	m.controllers = order
	m.logger.Info("reloaded admission controllers",
		"controllers", len(order), "fingerprint", next.GossipFingerprint())
	return nil
}

// Shutdown stops every controller, letting the calls already in them finish.
func (m *Manager) Shutdown() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.stopped = true
	controllers := m.controllers
	m.controllers = nil
	m.mu.Unlock()
	m.cancel()

	var wg sync.WaitGroup
	for _, c := range controllers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.stop()
		}()
	}
	wg.Wait()

	if m.runtimeDir != "" {
		_ = clearRuntimeDir(m.runtimeDir)
	}
}

// TotalTimeout bounds one whole admission, however many controllers it runs.
func (m *Manager) TotalTimeout() time.Duration {
	if m == nil {
		return config.DefaultAdmissionTotalTimeout
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cfg == nil || m.cfg.TotalTimeout <= 0 {
		return config.DefaultAdmissionTotalTimeout
	}
	return m.cfg.TotalTimeout
}

// clients is the running controllers as the external stage sees them.
func (m *Manager) clients() []client {
	controllers := m.Controllers()
	out := make([]client, 0, len(controllers))
	for _, c := range controllers {
		out = append(out, c)
	}
	return out
}
