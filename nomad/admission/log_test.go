// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs/config"
)

func TestSanitizeLog(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain text is left alone",
			in:   "the job was rejected",
			want: "the job was rejected",
		},
		{
			name: "a forged log line cannot be written",
			in:   "ok\n2026-01-01T00:00:00.000Z [ERROR] nomad: the cluster is on fire",
			want: "ok 2026-01-01T00:00:00.000Z [ERROR] nomad: the cluster is on fire",
		},
		{
			name: "terminal escapes are removed",
			in:   "\x1b[2J\x1b[31mred",
			want: "[2J [31mred",
		},
		{
			name: "invalid utf-8 is removed",
			in:   "before\xff\xfeafter",
			want: "before  after",
		},
		{
			name: "surrounding whitespace goes",
			in:   "\t  padded  \r\n",
			want: "padded",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			must.Eq(t, tc.want, sanitizeLog(tc.in))
		})
	}
}

func TestSanitizeLog_Caps(t *testing.T) {
	ci.Parallel(t)

	out := sanitizeLog(strings.Repeat("a", 4*maxLogMessage))
	must.LessEq(t, maxLogMessage, len(out))
	must.StrHasSuffix(t, truncationMarker, out)

	// Trailing whitespace is not worth a marker: nothing was really lost.
	out = sanitizeLog(strings.Repeat("a", maxLogMessage-len(truncationMarker)) +
		strings.Repeat(" ", 100))
	must.StrHasSuffix(t, "a", out)
}

func TestLimitedLogger_RateLimits(t *testing.T) {
	ci.Parallel(t)

	var buf bytes.Buffer
	logger := newLimitedLogger(hclog.New(&hclog.LoggerOptions{
		Output: &buf,
		Level:  hclog.Debug,
	}))

	for i := 0; i < logBurst*10; i++ {
		logger.Error(fmt.Sprintf("line %d", i))
	}

	lines := strings.Count(buf.String(), "\n")
	must.LessEq(t, logBurst+1, lines,
		must.Sprintf("a controller wrote %d lines and %d reached the log", logBurst*10, lines))
	must.Greater(t, 0, lines)
}

func TestLimitedLogger_ReportsWhatItDropped(t *testing.T) {
	ci.Parallel(t)

	var buf bytes.Buffer
	logger := newLimitedLogger(hclog.New(&hclog.LoggerOptions{
		Output: &buf,
		Level:  hclog.Debug,
	}))

	limited, ok := logger.(*limitedLogger)
	must.True(t, ok)

	for i := 0; i < logBurst*4; i++ {
		logger.Error("noise")
	}
	// Pretend the last report was long enough ago that the next allowed
	// message carries the count, rather than waiting half a minute for it.
	limited.budget.mu.Lock()
	limited.budget.lastReport = time.Now().Add(-2 * logSuppressedInterval)
	limited.budget.tokens = logBurst
	limited.budget.mu.Unlock()

	logger.Error("after the quiet")
	must.StrContains(t, buf.String(), "controller output was dropped")
}

// TestLimitedLogger_SharesOneBudget checks that a controller cannot get more
// of the log by writing under several names: go-plugin derives a sub-logger
// for the plugin's stderr, and it has to draw on the same budget.
func TestLimitedLogger_SharesOneBudget(t *testing.T) {
	ci.Parallel(t)

	var buf bytes.Buffer
	logger := newLimitedLogger(hclog.New(&hclog.LoggerOptions{
		Output: &buf,
		Level:  hclog.Debug,
	}))

	for i := 0; i < logBurst*10; i++ {
		logger.Named(fmt.Sprintf("sub%d", i)).Error("noise")
	}
	must.LessEq(t, logBurst+1, strings.Count(buf.String(), "\n"))
}

func TestLimitedLogger_DoesNotRepeatTheName(t *testing.T) {
	ci.Parallel(t)

	base := hclog.New(&hclog.LoggerOptions{Output: &bytes.Buffer{}}).Named("admission").Named("one")
	logger := newLimitedLogger(base)

	must.Eq(t, "admission.one", logger.Named("one").Name())
	must.Eq(t, "admission.one.two", logger.Named("two").Name())
}

func TestLimitedLogger_SanitizesArguments(t *testing.T) {
	ci.Parallel(t)

	var buf bytes.Buffer
	logger := newLimitedLogger(hclog.New(&hclog.LoggerOptions{
		Output: &buf,
		Level:  hclog.Debug,
	}))
	logger.Error("a message\nwith a newline", "detail", "a value\nwith one too")

	must.Eq(t, 1, strings.Count(buf.String(), "\n"))
	must.StrContains(t, buf.String(), "a message with a newline")
	must.StrContains(t, buf.String(), "a value with one too")
}

func TestPluginEnvironment(t *testing.T) {
	ci.Parallel(t)

	env := pluginEnvironment(&config.AdmissionControllerConfig{
		Env: map[string]string{"B": "2", "A": "1", "C": "3"},
	})
	must.Eq(t, []string{"A=1", "B=2", "C=3"}, env)

	must.SliceEmpty(t, pluginEnvironment(&config.AdmissionControllerConfig{}))
}

// TestSanitizeArgs_Keys covers the field names go-plugin takes from a JSON line
// a plugin wrote to stderr: they are the controller's text, not Wander's.
func TestSanitizeArgs_Keys(t *testing.T) {
	ci.Parallel(t)

	long := strings.Repeat("k", maxLogKey*2)

	args := sanitizeArgs([]any{
		"forged\n2026-12-31T00:00:00.000+0100 [ERROR] nomad: the leader is gone", "value",
		"escape\x1b[2J", "second",
		"\n\t ", "third",
		long, "fourth",
		42, "a non-string key is left to the logger",
	})

	must.Eq(t, "forged 2026-12-31T00:00:00.000+0100 [ERROR] nomad: the leader is gone", args[0])
	must.Eq(t, "escape [2J", args[2])
	// A name that was nothing but control characters still gets one, so the
	// value it belongs to is not left dangling.
	must.Eq(t, logKeyPlaceholder, args[4])
	must.Eq(t, 42, args[8])

	key, ok := args[6].(string)
	must.True(t, ok)
	must.Less(t, maxLogKey+1, len(key))
	must.StrHasSuffix(t, truncationMarker, key)
}
