// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package users

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/shoenig/test/must"
)

// TestWriteFileFor_FallbackIsNotWorldWritable asserts that the fallback used
// when the file cannot be given to the task user leaves it readable by that
// user but writable only by its owner. The umask is cleared while the file is
// written, as a umask of 022 would hide a world-writable mode; the umask is
// process wide, so this test does not run in parallel.
func TestWriteFileFor_FallbackIsNotWorldWritable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")

	umask := syscall.Umask(0)
	err := WriteFileFor(path, []byte("token"), "")
	syscall.Umask(umask)
	must.NoError(t, err)

	stat, err := os.Stat(path)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o644), stat.Mode().Perm())
}
