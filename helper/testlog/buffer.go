// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Concurrent Test Buffer
//
// Project: Wander
//
// A buffer that tests read while the code under test writes to it from other
// goroutines, such as a log sink attached to a running component.
// -------------------------------------------------------------------------------

package testlog

import (
	"bytes"
	"sync"
)

// Buffer is a bytes.Buffer that is safe for concurrent writes and reads.
type Buffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p to the buffer under its lock, so writers on other goroutines
// never race a reader.
func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far, read under the buffer's lock so it
// is safe while writers are still running.
func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
