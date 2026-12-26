// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/time/rate"
)

const (
	logLimiterInterval = time.Minute
	logLimiterKeys     = 1024
)

// logLimiter bounds how often a warning that callers can trigger is logged, to
// once a minute for each key. Callers choose the keys, so only the most
// recently used are remembered.
type logLimiter struct {
	seen *lru.Cache[string, *rate.Sometimes]
}

func newLogLimiter() *logLimiter {
	// The only error is for a size that is not positive
	seen, _ := lru.New[string, *rate.Sometimes](logLimiterKeys)
	return &logLimiter{seen: seen}
}

// allow reports whether the warning for key should be logged now
func (l *logLimiter) allow(key string) bool {
	entry := &rate.Sometimes{Interval: logLimiterInterval}
	if previous, ok, _ := l.seen.PeekOrAdd(key, entry); ok {
		entry = previous
	}
	allowed := false
	entry.Do(func() { allowed = true })
	return allowed
}
