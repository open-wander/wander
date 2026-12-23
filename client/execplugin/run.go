// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Plugin Process Runner
//
// Project: Wander
//
// Runs one plugin process with an explicit argument list and environment,
// keeps a bounded copy of its output and stops it when its context ends.
// Plugin output is also cleaned here before it reaches a log line or an
// error message.
// -------------------------------------------------------------------------------

package execplugin

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// WaitDelay is how long a run waits for a stopped plugin, and for its output
// pipes to close, before the plugin is killed and the run returns.
const WaitDelay = time.Second

// MaxDiagDetail bounds the sanitised plugin output kept in a diagnostic or an
// error message.
const MaxDiagDetail = 256

// TruncationMarker ends sanitised text that was cut, so a reader knows output
// was dropped. It counts toward MaxDiagDetail.
const TruncationMarker = " [truncated]"

// Limits bounds the captured output of a plugin run, in bytes. Output beyond
// a limit stops the plugin, with two exceptions. TruncateStdout discards
// stdout beyond its limit, reports it in RunResult.StdoutTruncated and lets
// the plugin run on. DiscardStderr sends stderr to the null device unread,
// and the Stderr limit is then ignored.
type Limits struct {
	Stdout         int
	Stderr         int
	TruncateStdout bool
	DiscardStderr  bool
}

// RunResult holds the bounded output of a plugin run. Overflow is set when
// output exceeded a limit and the plugin was stopped for it, StdoutTruncated
// when stdout exceeded its limit under Limits.TruncateStdout.
type RunResult struct {
	Stdout          []byte
	Stderr          []byte
	Overflow        bool
	StdoutTruncated bool
}

// Command is one plugin run. Env is the plugin's whole environment, since
// nothing is inherited from the agent. Dir is the working directory. Stop is
// the signal the plugin's process group gets when the run's context ends or
// a limit is exceeded, SIGKILL when unset.
type Command struct {
	Path   string
	Args   []string
	Env    []string
	Dir    string
	Stop   syscall.Signal
	Limits Limits
}

// Run runs a plugin with an explicit argv and exactly the given environment,
// never through a shell. Output is captured up to the command's limits. A
// plugin that has not exited WaitDelay after its stop signal is killed.
func Run(ctx context.Context, c Command) (RunResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var out, errb boundedBuffer
	out.limit = c.Limits.Stdout
	if !c.Limits.TruncateStdout {
		out.onOverflow = cancel
	}
	errb.limit, errb.onOverflow = c.Limits.Stderr, cancel

	cmd := exec.CommandContext(ctx, c.Path, c.Args...) // #nosec G204 -- path is a plugin file found by Discover or Lookup in an operator-configured plugin dir (regular file, executable, ID checked by ValidateID); argv is explicit and no shell is used
	cmd.Env = c.Env
	if cmd.Env == nil {
		cmd.Env = []string{} // nil would inherit the agent environment
	}
	cmd.Dir = c.Dir
	cmd.Stdin = nil
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if c.Limits.DiscardStderr {
		cmd.Stderr = nil
	}
	cmd.WaitDelay = WaitDelay
	stop := c.Stop
	if stop == 0 {
		stop = syscall.SIGKILL
	}
	configureProcess(cmd, stop)

	err := cmd.Run()
	// Run has returned, so the copying goroutines are done and the buffers
	// can be read without further synchronisation.
	res := RunResult{
		Stdout:          out.buf.Bytes(),
		Stderr:          errb.buf.Bytes(),
		Overflow:        (out.overflow && !c.Limits.TruncateStdout) || errb.overflow,
		StdoutTruncated: out.overflow && c.Limits.TruncateStdout,
	}
	return res, err
}

// boundedBuffer keeps at most limit bytes and discards the rest, always
// reporting a full write so the child is never blocked on a pipe.
type boundedBuffer struct {
	buf        bytes.Buffer
	limit      int
	overflow   bool
	onOverflow func()
}

// Write keeps what fits under the limit and calls onOverflow the first time
// something does not fit.
func (b *boundedBuffer) Write(p []byte) (int, error) {
	room := max(b.limit-b.buf.Len(), 0)
	if len(p) > room {
		b.buf.Write(p[:room])
		if !b.overflow {
			b.overflow = true
			if b.onOverflow != nil {
				b.onOverflow()
			}
		}
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

// Sanitize returns at most MaxDiagDetail bytes of b with control characters
// and invalid UTF-8 replaced by spaces. When printable output was dropped, the
// result ends with TruncationMarker and is still within MaxDiagDetail.
func Sanitize(b []byte) string {
	s, cut := sanitizeTo(b, MaxDiagDetail)
	if !cut {
		return s
	}
	s, _ = sanitizeTo(b, MaxDiagDetail-len(TruncationMarker))
	return s + TruncationMarker
}

// sanitizeTo cleans at most limit bytes of b. It reports whether anything
// other than whitespace was left out, by the limit or at a rune boundary.
func sanitizeTo(b []byte, limit int) (string, bool) {
	var sb strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		clean := r
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			clean = ' '
		}
		if sb.Len()+utf8.RuneLen(clean) > limit {
			break
		}
		b = b[n:]
		sb.WriteRune(clean)
	}
	cut := false
	for len(b) > 0 && !cut {
		r, n := utf8.DecodeRune(b)
		b = b[n:]
		cut = r != utf8.RuneError && unicode.IsPrint(r) && !unicode.IsSpace(r)
	}
	return strings.TrimSpace(sb.String()), cut
}
