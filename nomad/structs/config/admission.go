// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Controller Configuration
//
// Project: Wander
//
// The server agent configuration of external admission controllers: the
// ordered list of controllers, where their plugin binaries live, and what each
// controller is allowed to take. Controllers are configured here and nowhere
// else, so no API call can add, change or remove one.
// -------------------------------------------------------------------------------

package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
)

// Defaults for the admission block. The call timeout is short because a
// controller sits in the path of every job write; the total timeout bounds one
// admission however many controllers are configured.
const (
	// DefaultAdmissionTimeout is how long one call to one controller may take.
	DefaultAdmissionTimeout = 2 * time.Second

	// DefaultAdmissionStartupTimeout is how long a plugin has to complete its
	// handshake before it is stopped and counts as down.
	DefaultAdmissionStartupTimeout = 10 * time.Second

	// DefaultAdmissionTotalTimeout bounds one admission: every controller's
	// mutate and validate call together.
	DefaultAdmissionTotalTimeout = 10 * time.Second

	// DefaultAdmissionMaxMessageSize bounds a request to and a response from a
	// controller. It has to hold a job and the version it replaces, both as
	// JSON, which is why it is above gRPC's own 4 MiB default.
	DefaultAdmissionMaxMessageSize = 16 * 1024 * 1024
)

// Failure policies. They cover a controller that cannot answer, never a
// controller that answered with a violation: a rejection is a verdict and no
// policy ignores one.
const (
	// AdmissionFailurePolicyFail fails the submission when a controller cannot
	// answer. It is the default, because a controller that is down would
	// otherwise silently stop enforcing the rules it exists for.
	AdmissionFailurePolicyFail = "fail"

	// AdmissionFailurePolicyIgnore skips a controller that cannot answer. The
	// skip is logged, counted, recorded and returned to the submitter as a
	// warning.
	AdmissionFailurePolicyIgnore = "ignore"
)

// AdmissionFailurePolicies is every policy, for validation and for the error
// an unknown one produces.
var AdmissionFailurePolicies = []string{
	AdmissionFailurePolicyFail,
	AdmissionFailurePolicyIgnore,
}

// AdmissionConfig is the server's `admission` block: an ordered list of
// external controllers and where their plugin binaries live.
type AdmissionConfig struct {
	// PluginDir is the only directory plugin binaries load from. A controller
	// whose plugin resolves outside it fails validation.
	PluginDir string `hcl:"plugin_dir"`

	// TotalTimeout bounds one admission, whatever the controllers' own
	// timeouts add up to.
	TotalTimeout    time.Duration `hcl:"-"`
	TotalTimeoutHCL string        `hcl:"total_timeout" json:"-"`

	// Controllers is the pipeline, in the order they are configured. Order is
	// meaningful: one mutator may read what an earlier one set, and the last
	// writer of a field wins.
	Controllers []*AdmissionControllerConfig `hcl:"controller"`

	// ExtraKeysHCL surfaces unexpected keys, which fail validation.
	ExtraKeysHCL []string `hcl:",unusedKeys" json:"-"`
}

// AdmissionControllerConfig is one `controller "<name>"` block.
type AdmissionControllerConfig struct {
	// Name is the block label. It identifies the controller in errors, logs,
	// metrics and the admission record, and must be unique across every
	// configuration file.
	Name string `hcl:",key"`

	// Plugin is the name of a binary in PluginDir. It and Address are
	// alternatives: a controller must name exactly one.
	Plugin string `hcl:"plugin"`

	// SHA256 is the hex-encoded SHA-256 of that binary. It is required for a
	// plugin controller: without it the server has nothing to compare the
	// binary it is about to run against.
	SHA256 string `hcl:"sha256"`

	// Address is a remote controller's gRPC address. Remote controllers are
	// not implemented in this release; the key exists so that a configuration
	// written for one fails with an error that says so rather than with an
	// unknown key.
	Address string `hcl:"address"`

	// Timeout bounds one call to this controller.
	Timeout    time.Duration `hcl:"-"`
	TimeoutHCL string        `hcl:"timeout" json:"-"`

	// StartupTimeout is how long the plugin has to complete its handshake.
	StartupTimeout    time.Duration `hcl:"-"`
	StartupTimeoutHCL string        `hcl:"startup_timeout" json:"-"`

	// FailurePolicy is what happens when this controller cannot answer.
	FailurePolicy string `hcl:"failure_policy"`

	// SkipNamespaces are namespaces this controller is not called for. It is
	// the only way a job escapes a controller, and it is an operator's
	// decision, not a submitter's: there is no token or flag that bypasses a
	// controller.
	SkipNamespaces []string `hcl:"skip_namespaces"`

	// MaxMessageSize bounds a request to and a response from this controller.
	MaxMessageSize    int    `hcl:"-"`
	MaxMessageSizeHCL string `hcl:"max_message_size" json:"-"`

	// User runs the plugin as another user. A plugin never runs as root. The
	// operations guide recommends a dedicated unprivileged user, because the
	// agent's own user can read the keyring, the Raft data and the TLS keys.
	User string `hcl:"user"`

	// Env is the plugin's whole environment, besides the handshake value. The
	// server's own environment never reaches a plugin.
	Env map[string]string `hcl:"env"`

	// ExtraKeysHCL surfaces unexpected keys, which fail validation.
	ExtraKeysHCL []string `hcl:",unusedKeys" json:"-"`
}

// DefaultAdmissionConfig is the admission configuration of a server with no
// controllers, which is every server that does not configure one. It is not
// nil, so that a reload from no controllers to some is an ordinary merge.
func DefaultAdmissionConfig() *AdmissionConfig {
	return &AdmissionConfig{
		TotalTimeout: DefaultAdmissionTotalTimeout,
	}
}

// Enabled reports whether any controller is configured. Nothing about
// admission changes on a server where this is false: no controller is called,
// no record is written, and the gossip tag is absent.
func (a *AdmissionConfig) Enabled() bool {
	return a != nil && len(a.Controllers) > 0
}

// Copy returns a deep copy.
func (a *AdmissionConfig) Copy() *AdmissionConfig {
	if a == nil {
		return nil
	}
	nc := new(AdmissionConfig)
	*nc = *a
	nc.ExtraKeysHCL = slices.Clone(a.ExtraKeysHCL)
	nc.Controllers = make([]*AdmissionControllerConfig, len(a.Controllers))
	for i, c := range a.Controllers {
		nc.Controllers[i] = c.Copy()
	}
	return nc
}

// Copy returns a deep copy.
func (c *AdmissionControllerConfig) Copy() *AdmissionControllerConfig {
	if c == nil {
		return nil
	}
	nc := new(AdmissionControllerConfig)
	*nc = *c
	nc.SkipNamespaces = slices.Clone(c.SkipNamespaces)
	nc.ExtraKeysHCL = slices.Clone(c.ExtraKeysHCL)
	nc.Env = maps.Clone(c.Env)
	return nc
}

// Merge combines two admission configurations, as the agent does for several
// -config files. Controllers are appended in file order rather than replaced,
// because the list is a pipeline an operator may want to split across files; a
// name that appears twice fails validation afterwards.
func (a *AdmissionConfig) Merge(other *AdmissionConfig) *AdmissionConfig {
	result := a.Copy()
	if result == nil {
		result = DefaultAdmissionConfig()
	}
	if other == nil {
		return result
	}

	if other.PluginDir != "" {
		result.PluginDir = other.PluginDir
	}
	if other.TotalTimeoutHCL != "" {
		result.TotalTimeoutHCL = other.TotalTimeoutHCL
	}
	if other.TotalTimeout != 0 {
		result.TotalTimeout = other.TotalTimeout
	}
	result.ExtraKeysHCL = append(result.ExtraKeysHCL, other.ExtraKeysHCL...)
	for _, c := range other.Controllers {
		result.Controllers = append(result.Controllers, c.Copy())
	}
	return result
}

// Canonicalize parses the durations and sizes written as strings and fills the
// defaults. It is separate from Validate so that a caller sees defaulted
// values in the error messages Validate produces.
func (a *AdmissionConfig) Canonicalize() error {
	if a == nil {
		return nil
	}

	if a.TotalTimeoutHCL != "" {
		d, err := time.ParseDuration(a.TotalTimeoutHCL)
		if err != nil {
			return fmt.Errorf("admission: total_timeout %q is not a duration: %w", a.TotalTimeoutHCL, err)
		}
		a.TotalTimeout = d
	}
	if a.TotalTimeout == 0 {
		a.TotalTimeout = DefaultAdmissionTotalTimeout
	}

	for _, c := range a.Controllers {
		if err := c.canonicalize(); err != nil {
			return err
		}
	}
	return nil
}

func (c *AdmissionControllerConfig) canonicalize() error {
	named := func(format string, args ...any) error {
		return fmt.Errorf("admission controller %q: "+format, append([]any{c.Name}, args...)...)
	}

	if c.TimeoutHCL != "" {
		d, err := time.ParseDuration(c.TimeoutHCL)
		if err != nil {
			return named("timeout %q is not a duration: %w", c.TimeoutHCL, err)
		}
		c.Timeout = d
	}
	if c.Timeout == 0 {
		c.Timeout = DefaultAdmissionTimeout
	}

	if c.StartupTimeoutHCL != "" {
		d, err := time.ParseDuration(c.StartupTimeoutHCL)
		if err != nil {
			return named("startup_timeout %q is not a duration: %w", c.StartupTimeoutHCL, err)
		}
		c.StartupTimeout = d
	}
	if c.StartupTimeout == 0 {
		c.StartupTimeout = DefaultAdmissionStartupTimeout
	}

	if c.MaxMessageSizeHCL != "" {
		size, err := humanize.ParseBytes(c.MaxMessageSizeHCL)
		if err != nil {
			return named("max_message_size %q is not a size: %w", c.MaxMessageSizeHCL, err)
		}
		if size > uint64(maxAdmissionMessageSize) {
			return named("max_message_size %q is above the %s limit",
				c.MaxMessageSizeHCL, humanize.IBytes(uint64(maxAdmissionMessageSize)))
		}
		c.MaxMessageSize = int(size) // #nosec G115 -- bounded by maxAdmissionMessageSize just above
	}
	if c.MaxMessageSize == 0 {
		c.MaxMessageSize = DefaultAdmissionMaxMessageSize
	}

	if c.FailurePolicy == "" {
		c.FailurePolicy = AdmissionFailurePolicyFail
	}
	return nil
}

// maxAdmissionMessageSize caps what an operator may configure, so that a typo
// cannot let one admission allocate an unbounded buffer.
const maxAdmissionMessageSize = 256 * 1024 * 1024

// Validate checks the whole admission configuration. It returns every problem
// it finds rather than the first, because an operator fixing a configuration
// file wants to see all of them, and warnings separately: a warning does not
// stop the agent.
//
// It does not touch the file system. The checks that do — that the plugin
// binary exists, that its checksum matches, and that neither it nor any
// directory above it is writable by anyone else — belong to the controller
// manager, which is also what runs them again on reload.
func (a *AdmissionConfig) Validate() (warnings []error, err error) {
	if a == nil {
		return nil, nil
	}

	var errs []error

	if len(a.ExtraKeysHCL) > 0 {
		errs = append(errs, fmt.Errorf("admission: unexpected keys %s",
			strings.Join(sorted(a.ExtraKeysHCL), ", ")))
	}

	if a.TotalTimeout <= 0 {
		errs = append(errs, fmt.Errorf("admission: total_timeout must be greater than zero, got %s", a.TotalTimeout))
	}

	if len(a.Controllers) == 0 {
		// Nothing else can be wrong: plugin_dir alone configures no
		// controller, and a server with none behaves as it always has.
		return nil, errors.Join(errs...)
	}

	if a.PluginDir == "" {
		errs = append(errs, errors.New("admission: plugin_dir is required when a controller is configured"))
	} else if !filepath.IsAbs(a.PluginDir) {
		errs = append(errs, fmt.Errorf("admission: plugin_dir %q must be an absolute path", a.PluginDir))
	}

	seen := make(map[string]struct{}, len(a.Controllers))
	var sum time.Duration
	for _, c := range a.Controllers {
		if _, dup := seen[c.Name]; dup {
			errs = append(errs, fmt.Errorf("admission controller %q: configured more than once", c.Name))
		}
		seen[c.Name] = struct{}{}

		errs = append(errs, c.validate(a.PluginDir)...)
		sum += c.Timeout
	}

	if sum > a.TotalTimeout {
		warnings = append(warnings, fmt.Errorf(
			"admission: the controllers' timeouts add up to %s, above total_timeout %s, so an admission can be cut short before the last controller is called",
			sum, a.TotalTimeout))
	}

	return warnings, errors.Join(errs...)
}

// validate checks one controller. Every error names the controller, so an
// operator reading the agent's refusal to start knows which block to fix.
func (c *AdmissionControllerConfig) validate(pluginDir string) []error {
	named := func(format string, args ...any) error {
		return fmt.Errorf("admission controller %q: "+format, append([]any{c.Name}, args...)...)
	}

	var errs []error

	if c.Name == "" {
		errs = append(errs, errors.New("admission: a controller block needs a name"))
	} else if err := validateAdmissionName(c.Name); err != nil {
		errs = append(errs, named("%w", err))
	}

	if len(c.ExtraKeysHCL) > 0 {
		errs = append(errs, named("unexpected keys %s", strings.Join(sorted(c.ExtraKeysHCL), ", ")))
	}

	switch {
	case c.Plugin != "" && c.Address != "":
		errs = append(errs, named("names both plugin and address; a controller is one or the other"))
	case c.Plugin == "" && c.Address == "":
		errs = append(errs, named("names neither plugin nor address"))
	case c.Address != "":
		errs = append(errs, named("remote controllers are not supported in this release; use plugin"))
	default:
		errs = append(errs, c.validatePlugin(pluginDir)...)
	}

	if !slices.Contains(AdmissionFailurePolicies, c.FailurePolicy) {
		errs = append(errs, named("unknown failure_policy %q; it must be %s",
			c.FailurePolicy, strings.Join(AdmissionFailurePolicies, " or ")))
	}

	if c.Timeout <= 0 {
		errs = append(errs, named("timeout must be greater than zero, got %s", c.Timeout))
	}
	if c.StartupTimeout <= 0 {
		errs = append(errs, named("startup_timeout must be greater than zero, got %s", c.StartupTimeout))
	}
	if c.MaxMessageSize <= 0 {
		errs = append(errs, named("max_message_size must be greater than zero, got %d", c.MaxMessageSize))
	}

	for _, ns := range c.SkipNamespaces {
		if ns == "" {
			errs = append(errs, named("skip_namespaces holds an empty namespace"))
		}
	}

	for key := range c.Env {
		if key == "" {
			errs = append(errs, named("env holds an empty variable name"))
		}
		if strings.ContainsRune(key, '=') || strings.ContainsRune(key, 0) {
			errs = append(errs, named("env variable name %q holds an = or a null byte", key))
		}
	}

	return errs
}

// validatePlugin checks the plugin name and its checksum without reading the
// file. The binary itself is checked when it is started.
func (c *AdmissionControllerConfig) validatePlugin(pluginDir string) []error {
	named := func(format string, args ...any) error {
		return fmt.Errorf("admission controller %q: "+format, append([]any{c.Name}, args...)...)
	}

	var errs []error

	// The plugin is a file name within plugin_dir, not a path. Anything that
	// resolves elsewhere is refused here rather than being resolved and then
	// trusted.
	if c.Plugin != filepath.Base(c.Plugin) || c.Plugin == "." || c.Plugin == ".." {
		errs = append(errs, named("plugin %q is not a file name in plugin_dir", c.Plugin))
	} else if err := validateAdmissionName(c.Plugin); err != nil {
		errs = append(errs, named("plugin %q: %w", c.Plugin, err))
	} else if pluginDir != "" {
		resolved := filepath.Join(pluginDir, c.Plugin)
		if filepath.Dir(resolved) != filepath.Clean(pluginDir) {
			errs = append(errs, named("plugin %q resolves outside plugin_dir", c.Plugin))
		}
	}

	switch {
	case c.SHA256 == "":
		errs = append(errs, named("sha256 is required; without it the server cannot tell the binary it is about to run from any other"))
	default:
		sum, err := hex.DecodeString(c.SHA256)
		if err != nil {
			errs = append(errs, named("sha256 %q is not hexadecimal", c.SHA256))
		} else if len(sum) != sha256.Size {
			errs = append(errs, named("sha256 %q is %d bytes, not %d", c.SHA256, len(sum), sha256.Size))
		}
	}

	return errs
}

// validateAdmissionName holds a controller name and a plugin file name to
// characters that are safe in a path, a log line, a metric label and a gossip
// tag, so that none of them has to escape it.
func validateAdmissionName(name string) error {
	const maxLen = 64
	if len(name) > maxLen {
		return fmt.Errorf("name %q is longer than %d characters", name, maxLen)
	}
	if name == "" || name[0] == '.' || name[0] == '-' {
		return fmt.Errorf("name %q must start with a letter or a digit", name)
	}
	for i := range len(name) {
		ch := name[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
		case ch == '.' || ch == '_' || ch == '-':
		default:
			return fmt.Errorf("name %q holds %q; only letters, digits, dots, underscores and dashes are allowed",
				name, string(ch))
		}
	}
	return nil
}

// Fingerprint is a stable digest of everything about this server's admission
// configuration that changes what a job write is checked against, including
// the values in env, because those can point two servers at different policy
// files. The plugin checksum is part of it, because a different binary is a
// different controller. The plugin directory is not: the same controller
// installed under two paths enforces the same rules.
//
// This one never leaves the server. It is what a reload compares to decide
// whether anything changed. Anything published to a peer or stored beside a
// job uses PublishedFingerprint, because a reader who knows the rest of the
// configuration could otherwise test guesses for a secret in env against the
// digest offline.
func (a *AdmissionConfig) Fingerprint() string {
	return a.fingerprint(true)
}

// PublishedFingerprint is the digest a server may show to anyone who can read
// it: the same configuration, with the names of the env variables but not
// their values.
//
// The cost is that two servers whose controllers differ only in the value of
// an env variable publish the same fingerprint, so the peer comparison does
// not catch that case. A reload still restarts the controller, and the server
// log names it, so the change is not invisible — only not visible to a peer.
// That is the better trade: whoever may read a job, or a member list, is not
// necessarily whoever may read the agent's configuration file.
func (a *AdmissionConfig) PublishedFingerprint() string {
	return a.fingerprint(false)
}

func (a *AdmissionConfig) fingerprint(withEnvValues bool) string {
	if !a.Enabled() {
		return ""
	}

	h := sha256.New()
	fmt.Fprintf(h, "total_timeout=%s\n", a.TotalTimeout)
	for _, c := range a.Controllers {
		// The order of the controllers is part of the fingerprint: one mutator
		// may read what an earlier one set.
		fmt.Fprintf(h, "controller=%s\n", c.Name)
		fmt.Fprintf(h, "plugin=%s\n", c.Plugin)
		fmt.Fprintf(h, "sha256=%s\n", strings.ToLower(c.SHA256))
		fmt.Fprintf(h, "address=%s\n", c.Address)
		fmt.Fprintf(h, "user=%s\n", c.User)
		fmt.Fprintf(h, "timeout=%s\n", c.Timeout)
		fmt.Fprintf(h, "startup_timeout=%s\n", c.StartupTimeout)
		fmt.Fprintf(h, "failure_policy=%s\n", c.FailurePolicy)
		fmt.Fprintf(h, "max_message_size=%d\n", c.MaxMessageSize)
		// Skipped namespaces are a set, so two servers that list them in a
		// different order enforce the same rules and must agree.
		for _, ns := range sorted(c.SkipNamespaces) {
			fmt.Fprintf(h, "skip_namespace=%s\n", ns)
		}
		for _, key := range sorted(slices.Collect(maps.Keys(c.Env))) {
			if withEnvValues {
				fmt.Fprintf(h, "env=%s=%s\n", key, c.Env[key])
			} else {
				fmt.Fprintf(h, "env=%s\n", key)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// GossipFingerprint is the part of the published fingerprint a server puts in
// a serf tag. Serf limits all the tags of one member to 512 bytes together and
// servers already set sixteen, so the tag holds a prefix rather than the whole
// digest.
func (a *AdmissionConfig) GossipFingerprint() string {
	const tagLen = 16
	fp := a.PublishedFingerprint()
	if len(fp) <= tagLen {
		return fp
	}
	return fp[:tagLen]
}

// Controller returns the controller configured under a name.
func (a *AdmissionConfig) Controller(name string) *AdmissionControllerConfig {
	if a == nil {
		return nil
	}
	for _, c := range a.Controllers {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// NeedsRestart reports whether a controller has to be stopped and started
// again to pick up a configuration change, rather than having the change
// applied in place. Only what the plugin process itself is built from counts:
// a change to the timeouts, the skipped namespaces, the failure policy or the
// message size applies without a restart, which is what keeps the recovery
// runbook non-disruptive.
func (c *AdmissionControllerConfig) NeedsRestart(other *AdmissionControllerConfig) bool {
	if c == nil || other == nil {
		return c != other
	}
	if c.Plugin != other.Plugin ||
		!strings.EqualFold(c.SHA256, other.SHA256) ||
		c.Address != other.Address ||
		c.User != other.User ||
		c.StartupTimeout != other.StartupTimeout {
		return true
	}
	return !maps.Equal(c.Env, other.Env)
}

// SkipsNamespace reports whether this controller is not called for a
// namespace.
func (c *AdmissionControllerConfig) SkipsNamespace(namespace string) bool {
	return c != nil && slices.Contains(c.SkipNamespaces, namespace)
}

// sorted returns a sorted copy, so that a digest and an error message do not
// depend on map or file order.
func sorted(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	return out
}
