// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secrets Plugin Protocol
//
// Project: Wander
//
// Runs the secrets plugins an operator installs in the secrets directory of
// the client's common plugin directory. A plugin is asked for its version
// when the client starts or reloads, and for a secret's values when a task
// that uses it starts. The protocol and its error texts follow Nomad 2.1.1,
// observed as a black box.
// -------------------------------------------------------------------------------

// Package secretsplugin runs secrets provider plugins.
package secretsplugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/open-wander/wander/client/execplugin"
	"github.com/open-wander/wander/nomad/structs"
)

// OperationFingerprint and OperationFetch are the operations a plugin is
// asked for, given as its first argument and in EnvOperation.
const (
	OperationFingerprint = "fingerprint"
	OperationFetch       = "fetch"
	EnvOperation         = "CPI_OPERATION"
)

// DefaultTimeout is how long one plugin run may take before the plugin's
// process group gets SIGTERM.
const DefaultTimeout = 60 * time.Second

// MaxOutput is the most a plugin may print, in bytes. A plugin that prints
// more is stopped and its run fails; Nomad documents no limit.
const MaxOutput = 1 << 20

// pluginType is the type a plugin must report when it is fingerprinted.
const pluginType = "secrets"

// rules reserve the names of the built-in providers, which a plugin never
// replaces, and skip plugins that anyone but root or the agent's user could
// replace: files or a directory owned by another user, files writable by
// users other than the owner, and a directory group or others can write.
var rules = execplugin.Rules{
	Reserved:     []string{structs.SecretProviderNomad, structs.SecretProviderVault},
	SkipWritable: true,
	CheckOwner:   true,
}

// ErrOutputTooLarge is returned by Fetch when a plugin prints more than
// MaxOutput bytes.
var ErrOutputTooLarge = fmt.Errorf("plugin printed more than %d bytes", MaxOutput)

// ResponseError is an error a plugin reported in its fetch response, as
// opposed to a failure to run the plugin or to read what it printed.
type ResponseError struct {
	Message string
}

// Error returns the message the plugin printed. It may hold secret values,
// so it must be redacted before it is shown.
func (e *ResponseError) Error() string {
	return e.Message
}

// FetchRequest is one secret to fetch: the path the job gave, the job it
// belongs to, and the secret's env values after interpolation.
type FetchRequest struct {
	Path      string
	JobID     string
	Namespace string
	Env       map[string]string
}

// unsafeEnv and unsafeEnvPrefixes name the variables a secret's env never
// gives a plugin: those that make the dynamic loader, a shell or a language
// runtime load other code, and those that point common tools at their config
// files. The job author sets the env and the plugin runs as the agent's user,
// so any of them could run the job author's code as that user.
var (
	unsafeEnv = []string{
		"BASHOPTS", "BASH_ENV", "CDPATH", "CLASSPATH", "CURL_HOME", "ENV",
		"GCONV_PATH", "GLIBC_TUNABLES", "HOME", "HOSTALIASES", "IFS",
		"JDK_JAVA_OPTIONS", "LOCPATH", "NLSPATH", "PATH", "PHPRC",
		"PHP_INI_SCAN_DIR", "PS4", "SHELLOPTS", "WGETRC", "XDG_CONFIG_HOME",
		"ZDOTDIR", "_JAVA_OPTIONS",
	}
	unsafeEnvPrefixes = []string{
		"BASH_FUNC_", "DYLD_", "GIT_", "JAVA_", "LD_", "LUA_", "NODE_", "PERL",
		"PYTHON", "RUBY",
	}
)

// SafeEnv splits a secret's env into the variables a plugin may be given and
// the sorted names of those it may not. The denylist covers the known ways to
// make a process run other code, but no list can name them all.
func SafeEnv(env map[string]string) (map[string]string, []string) {
	safe := make(map[string]string, len(env))
	var dropped []string
	for k, v := range env {
		unsafe := slices.Contains(unsafeEnv, k) || slices.ContainsFunc(unsafeEnvPrefixes, func(p string) bool {
			return strings.HasPrefix(k, p)
		})
		if unsafe {
			dropped = append(dropped, k)
			continue
		}
		safe[k] = v
	}
	slices.Sort(dropped)
	return safe, dropped
}

// Discover lists the secrets plugins in dir with the rules every plugin
// directory has, also skipping built-in provider names and writable files.
func Discover(dir string, list execplugin.Lister) ([]execplugin.Candidate, []execplugin.Diagnostic) {
	return execplugin.Discover(dir, list, rules)
}

// Lookup finds the plugin a secret names when the secret is fetched, with the
// same checks as Discover, since the file may have changed since then.
func Lookup(dir, name string) (execplugin.Candidate, error) {
	return execplugin.Lookup(dir, name, rules)
}

// Runner runs secrets plugins. A zero Timeout means DefaultTimeout.
type Runner struct {
	Timeout time.Duration
}

// Fingerprint asks a plugin for its version. It returns the version as the
// plugin printed it, or a diagnostic saying why the plugin is not listed.
func (r Runner) Fingerprint(ctx context.Context, c execplugin.Candidate) (string, *execplugin.Diagnostic) {
	tctx, cancel := context.WithTimeout(ctx, r.timeout())
	defer cancel()
	res, err := run(tctx, c, []string{OperationFingerprint}, nil)

	fail := func(reason, detail string) (string, *execplugin.Diagnostic) {
		return "", &execplugin.Diagnostic{ID: c.ID, Reason: reason, Detail: detail}
	}
	switch {
	case res.Overflow:
		return fail(execplugin.ReasonOutputTooLarge, "")
	case ctx.Err() != nil:
		return fail(execplugin.ReasonCanceled, "")
	case errors.Is(tctx.Err(), context.DeadlineExceeded):
		return fail(execplugin.ReasonTimeout, "")
	case err != nil:
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			return fail(execplugin.ReasonNonZeroExit, err.Error())
		}
		return fail(execplugin.ReasonStartFailed, execplugin.Sanitize([]byte(err.Error())))
	}

	v, err := execplugin.ParseVersion(res.Stdout, pluginType)
	switch {
	case errors.Is(err, execplugin.ErrInvalidType):
		return fail(execplugin.ReasonInvalidType, execplugin.Sanitize(res.Stdout))
	case errors.Is(err, execplugin.ErrInvalidOutput):
		return fail(execplugin.ReasonInvalidOutput, execplugin.Sanitize(res.Stdout))
	case err != nil:
		return fail(execplugin.ReasonInvalidVersion, execplugin.Sanitize(res.Stdout))
	}
	return v, nil
}

// Fetch asks a plugin for the values at a secret's path. A plugin that exits
// non-zero, prints anything but one JSON object of string values, or runs
// past its timeout fails with Go's error text, as in Nomad 2.1.1. An error
// the plugin reports is a *ResponseError. A null value is an empty string,
// and a response without a result has no values.
func (r Runner) Fetch(ctx context.Context, c execplugin.Candidate, req FetchRequest) (map[string]string, error) {
	env := make([]string, 0, len(req.Env)+2)
	for _, k := range slices.Sorted(maps.Keys(req.Env)) {
		env = append(env, k+"="+req.Env[k])
	}
	// The protocol variables come last, so a secret's env cannot replace them.
	env = append(env, "NOMAD_JOB_ID="+req.JobID, "NOMAD_NAMESPACE="+req.Namespace)

	tctx, cancel := context.WithTimeout(ctx, r.timeout())
	defer cancel()
	res, err := run(tctx, c, []string{OperationFetch, req.Path}, env)
	switch {
	case res.Overflow:
		return nil, ErrOutputTooLarge
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, err
	}
	return parseFetch(res.Stdout)
}

// timeout returns the configured run timeout, or DefaultTimeout when none is
// set.
func (r Runner) timeout() time.Duration {
	if r.Timeout > 0 {
		return r.Timeout
	}
	return DefaultTimeout
}

// parseFetch reads a fetch response. The struct is anonymous so that a value
// of the wrong type gives Nomad 2.1.1's error text, which names the field
// ".result.<key>".
func parseFetch(stdout []byte) (map[string]string, error) {
	var resp struct {
		Result map[string]string `json:"result"`
		Error  *string           `json:"error"`
	}
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, &ResponseError{Message: *resp.Error}
	}
	return resp.Result, nil
}

// run starts a plugin in the root directory, with the operation as its first
// argument and in EnvOperation and only the given variables besides. A plugin
// past its deadline gets SIGTERM, and its stderr is never read.
func run(ctx context.Context, c execplugin.Candidate, args, env []string) (execplugin.RunResult, error) {
	return execplugin.Run(ctx, execplugin.Command{
		Path:   c.Path,
		Args:   args,
		Env:    append(env, EnvOperation+"="+args[0]),
		Dir:    "/",
		Stop:   syscall.SIGTERM,
		Limits: execplugin.Limits{Stdout: MaxOutput, DiscardStderr: true},
	})
}
