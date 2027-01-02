// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	hclog "github.com/hashicorp/go-hclog"
)

const (
	// maxLogMessage bounds one message or one string argument forwarded from a
	// controller. A controller writes to stderr whatever it likes, and the
	// server log is read by operators and shipped to log collectors.
	maxLogMessage = 1024

	// maxLogKey bounds a field name forwarded from a controller. go-plugin
	// parses a JSON line a plugin writes to stderr and passes the plugin's own
	// field names on as keys, so a key is the controller's text too, and it has
	// no natural length to fall back on.
	maxLogKey = 128

	// logKeyPlaceholder stands in for a field name that was nothing but
	// control characters, so that the value it belongs to still has a name.
	logKeyPlaceholder = "field"

	// logBurst and logPerSecond are the budget for messages carrying a
	// controller's own output. A controller in a crash loop can otherwise fill
	// a disk faster than anyone notices the crash itself.
	logBurst     = 20
	logPerSecond = 5

	// logSuppressedInterval is how often a line is emitted saying how much was
	// dropped, so the suppression is never silent.
	logSuppressedInterval = 30 * time.Second

	truncationMarker = " […]"
)

// limitedLogger wraps a logger so that everything a controller process says
// reaches the server log sanitised, length-capped and rate-limited. It is the
// logger handed to go-plugin, which forwards the plugin's stderr through it.
//
// Embedding keeps the methods that only inspect the logger, so only the ones
// that emit a record need wrapping.
type limitedLogger struct {
	hclog.Logger
	budget *logBudget
}

// logBudget is a token bucket shared by a logger and everything derived from
// it with Named or With, so one controller has one budget however many
// sub-loggers go-plugin makes.
type logBudget struct {
	mu         sync.Mutex
	tokens     float64
	last       time.Time
	dropped    uint64
	lastReport time.Time
}

func newLimitedLogger(base hclog.Logger) hclog.Logger {
	now := time.Now()
	return &limitedLogger{
		Logger: base,
		budget: &logBudget{tokens: logBurst, last: now, lastReport: now},
	}
}

// allow reports whether a message may be emitted, and returns the number of
// messages dropped since the last report when it is time to say so.
func (b *logBudget) allow() (bool, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	b.tokens = min(float64(logBurst), b.tokens+now.Sub(b.last).Seconds()*logPerSecond)
	b.last = now

	if b.tokens < 1 {
		b.dropped++
		return false, 0
	}
	b.tokens--

	if b.dropped > 0 && now.Sub(b.lastReport) >= logSuppressedInterval {
		dropped := b.dropped
		b.dropped = 0
		b.lastReport = now
		return true, dropped
	}
	return true, 0
}

func (l *limitedLogger) emit(level hclog.Level, msg string, args ...any) {
	allowed, dropped := l.budget.allow()
	if !allowed {
		return
	}
	if dropped > 0 {
		l.Logger.Warn("controller output was dropped to keep the log bounded",
			"dropped", dropped)
	}
	l.Logger.Log(level, sanitizeLog(msg), sanitizeArgs(args)...)
}

func (l *limitedLogger) Log(level hclog.Level, msg string, args ...any) {
	l.emit(level, msg, args...)
}

func (l *limitedLogger) Trace(msg string, args ...any) {
	l.emit(hclog.Trace, msg, args...)
}

func (l *limitedLogger) Debug(msg string, args ...any) {
	l.emit(hclog.Debug, msg, args...)
}

func (l *limitedLogger) Info(msg string, args ...any) {
	l.emit(hclog.Info, msg, args...)
}

func (l *limitedLogger) Warn(msg string, args ...any) {
	l.emit(hclog.Warn, msg, args...)
}

func (l *limitedLogger) Error(msg string, args ...any) {
	l.emit(hclog.Error, msg, args...)
}

// Named derives a sub-logger, except where the name is the one this logger
// already ends with. go-plugin names its stderr forwarder after the file it
// launched, and the server's copy of the binary is named after the controller,
// so without this every line a controller writes would carry its name twice.
func (l *limitedLogger) Named(name string) hclog.Logger {
	if current := l.Logger.Name(); current == name || strings.HasSuffix(current, "."+name) {
		return l
	}
	return &limitedLogger{Logger: l.Logger.Named(name), budget: l.budget}
}

func (l *limitedLogger) ResetNamed(name string) hclog.Logger {
	return &limitedLogger{Logger: l.Logger.ResetNamed(name), budget: l.budget}
}

func (l *limitedLogger) With(args ...any) hclog.Logger {
	return &limitedLogger{Logger: l.Logger.With(sanitizeArgs(args)...), budget: l.budget}
}

// sanitizeArgs caps and cleans the strings in a set of log arguments, keys as
// well as values. A plugin that writes a JSON line to stderr has its own field
// names passed on as keys by go-plugin, so a key carries no more trust than a
// value: a newline in one forges a log line just as well.
func sanitizeArgs(args []any) []any {
	for i, arg := range args {
		s, ok := arg.(string)
		if !ok {
			continue
		}
		if i%2 == 0 {
			args[i] = sanitizeLogKey(s)
			continue
		}
		args[i] = sanitizeLog(s)
	}
	return args
}

// sanitizeLogKey cleans a field name and caps it harder than a value, because
// a name is short by nature and a long one is either a mistake or an attempt to
// push the rest of the line out of view.
func sanitizeLogKey(s string) string {
	out := sanitizeTo(s, maxLogKey)
	if out == "" {
		return logKeyPlaceholder
	}
	return out
}

// sanitizeLog replaces control characters and invalid UTF-8 with spaces and
// caps the result. Newlines and terminal escapes in a controller's output
// would otherwise forge log lines.
func sanitizeLog(s string) string {
	return sanitizeTo(s, maxLogMessage)
}

func sanitizeTo(s string, limit int) string {
	var sb strings.Builder
	cut := false
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		clean := r
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			clean = ' '
		}
		if sb.Len()+utf8.RuneLen(clean) > limit-len(truncationMarker) {
			cut = true
			break
		}
		s = s[n:]
		sb.WriteRune(clean)
	}
	out := strings.TrimSpace(sb.String())
	if cut && strings.TrimSpace(s) != "" {
		out += truncationMarker
	}
	return out
}
