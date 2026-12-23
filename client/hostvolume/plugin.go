// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// Package hostvolume discovers and runs dynamic host volume plugins, the
// operator-installed executables found in the client's host volume plugin
// directory.
//
// Wander policy for everything the recorded public evidence leaves open is
// documented in docs/compatibility/dynamic-host-volumes-provenance.md.
package hostvolume

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/open-wander/wander/client/execplugin"
)

const (
	// OperationFingerprint is the first argument a plugin receives to
	// report its version.
	OperationFingerprint = "fingerprint"

	// EnvOperation names the protocol variable carrying the operation.
	EnvOperation = "DHV_OPERATION"

	// DefaultFingerprintTimeout is the recorded fingerprint time limit.
	DefaultFingerprintTimeout = 5 * time.Second

	// DefaultStdoutLimit and DefaultStderrLimit bound captured output in
	// bytes. Output beyond the limit kills the plugin.
	DefaultStdoutLimit = 1024
	DefaultStderrLimit = 1024

	// MaxCandidates caps how many plugins one discovery pass returns.
	MaxCandidates = execplugin.MaxCandidates

	// MaxIDLen and MaxVersionLen bound advertised strings.
	MaxIDLen      = execplugin.MaxIDLen
	MaxVersionLen = execplugin.MaxVersionLen

	// MaxDiagDetail bounds the sanitised plugin output kept in a diagnostic.
	MaxDiagDetail = execplugin.MaxDiagDetail

	// BuiltinMkdirID is the identity reserved for the built-in directory
	// plugin; an external file with this name is never run.
	BuiltinMkdirID = "mkdir"

	// pluginPath is the fixed PATH given to plugins so that script plugins
	// can find basic tools. It is the only non-protocol variable.
	pluginPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

	waitDelay = execplugin.WaitDelay

	// truncationMarker ends a diagnostic that was cut.
	truncationMarker = execplugin.TruncationMarker
)

// Reason codes for diagnostics, shared with the other plugin kinds. Their
// meanings are documented in the execplugin package.
const (
	ReasonListFailed     = execplugin.ReasonListFailed
	ReasonTooManyPlugins = execplugin.ReasonTooManyPlugins
	ReasonNotExecutable  = execplugin.ReasonNotExecutable
	ReasonInvalidID      = execplugin.ReasonInvalidID
	ReasonReservedID     = execplugin.ReasonReservedID
	ReasonStartFailed    = execplugin.ReasonStartFailed
	ReasonTimeout        = execplugin.ReasonTimeout
	ReasonCanceled       = execplugin.ReasonCanceled
	ReasonOutputTooLarge = execplugin.ReasonOutputTooLarge
	ReasonNonZeroExit    = execplugin.ReasonNonZeroExit
	ReasonInvalidOutput  = execplugin.ReasonInvalidOutput
	ReasonInvalidVersion = execplugin.ReasonInvalidVersion
	ReasonUnsupportedOS  = execplugin.ReasonUnsupportedOS
)

// Candidate, Diagnostic, Lister, Limits and RunResult are the shared plugin
// runner's types, kept under their host volume names.
type (
	Candidate  = execplugin.Candidate
	Diagnostic = execplugin.Diagnostic
	Lister     = execplugin.Lister
	Limits     = execplugin.Limits
	RunResult  = execplugin.RunResult
)

// hostVolumeRules reserves the built-in plugin's name. Files others can
// write are still run, as before plugin directories shared a runner.
var hostVolumeRules = execplugin.Rules{Reserved: []string{BuiltinMkdirID}}

// Discover lists dir and returns its executable plugins sorted by ID, with
// the rules described in execplugin.Discover.
func Discover(dir string) ([]Candidate, []Diagnostic) {
	return DiscoverWith(dir, os.ReadDir)
}

// DiscoverWith is Discover with an injectable lister. An external file named
// like the built-in plugin is excluded with ReasonReservedID.
func DiscoverWith(dir string, list Lister) ([]Candidate, []Diagnostic) {
	return execplugin.Discover(dir, list, hostVolumeRules)
}

// ValidateID checks a plugin ID: 1 to MaxIDLen characters from
// [A-Za-z0-9._-], not starting with a dot.
func ValidateID(id string) error {
	return execplugin.ValidateID(id)
}

// ParseVersion validates fingerprint stdout as described in
// execplugin.ParseVersion. Host volume plugins report no type.
func ParseVersion(stdout []byte) (string, error) {
	return execplugin.ParseVersion(stdout, "")
}

// runPlugin runs path with an explicit argv and exactly the given
// environment, in the plugin's own directory. Output beyond either limit
// kills the plugin, and on Unix cancellation kills its whole process group.
func runPlugin(ctx context.Context, path string, args, env []string, limits Limits) (RunResult, error) {
	return execplugin.Run(ctx, execplugin.Command{
		Path:   path,
		Args:   args,
		Env:    env,
		Dir:    filepath.Dir(path),
		Limits: limits,
	})
}

// sanitize bounds and cleans plugin output for a diagnostic, as described in
// execplugin.Sanitize.
func sanitize(b []byte) string {
	return execplugin.Sanitize(b)
}

// Result is the outcome of fingerprinting one candidate.
type Result struct {
	ID      string
	Version string
	Healthy bool
	Diag    *Diagnostic
}

// Runner fingerprints plugins. Zero fields take their defaults.
type Runner struct {
	Timeout time.Duration
	Limits  Limits
}

// Fingerprint runs the candidate's fingerprint operation: argv is
// ["fingerprint"], the environment is DHV_OPERATION=fingerprint plus a fixed
// PATH, and a healthy plugin exits 0 with a JSON object such as
// {"version": "0.0.1"} on stdout (see ParseVersion).
func (r Runner) Fingerprint(ctx context.Context, c Candidate) Result {
	start := time.Now()
	res := r.fingerprint(ctx, c)
	outcome := OutcomeOK
	if res.Diag != nil {
		outcome = outcomeLabel(res.Diag.Reason)
	}
	observePluginOp(c.ID, OperationFingerprint, outcome, start)
	return res
}

func (r Runner) fingerprint(ctx context.Context, c Candidate) Result {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultFingerprintTimeout
	}
	limits := r.Limits
	if limits.Stdout <= 0 {
		limits.Stdout = DefaultStdoutLimit
	}
	if limits.Stderr <= 0 {
		limits.Stderr = DefaultStderrLimit
	}

	fail := func(reason, detail string) Result {
		return Result{ID: c.ID, Diag: &Diagnostic{ID: c.ID, Reason: reason, Detail: detail}}
	}

	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	env := []string{EnvOperation + "=" + OperationFingerprint, "PATH=" + pluginPath}
	res, err := runPlugin(tctx, c.Path, []string{OperationFingerprint}, env, limits)

	switch {
	case res.Overflow:
		return fail(ReasonOutputTooLarge, "")
	case ctx.Err() != nil:
		return fail(ReasonCanceled, "")
	case errors.Is(tctx.Err(), context.DeadlineExceeded):
		return fail(ReasonTimeout, "")
	case err != nil:
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			return fail(ReasonNonZeroExit, fmt.Sprintf("exit %d: %s", ee.ExitCode(), sanitize(res.Stderr)))
		}
		return fail(ReasonStartFailed, sanitize([]byte(err.Error())))
	}

	v, verr := ParseVersion(res.Stdout)
	if verr != nil {
		reason := ReasonInvalidVersion
		if errors.Is(verr, execplugin.ErrInvalidOutput) {
			reason = ReasonInvalidOutput
		}
		return fail(reason, sanitize(res.Stdout))
	}
	return Result{ID: c.ID, Version: v, Healthy: true}
}
