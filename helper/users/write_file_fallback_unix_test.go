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

// TestWriteFileFor_ReportsBothErrors writes for a user that does not exist to
// a path whose parent is a regular file, so the owned write and the fallback
// both fail. The error must name the failed user lookup as well as the failed
// fallback write.
func TestWriteFileFor_ReportsBothErrors(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	must.NoError(t, os.WriteFile(parent, nil, 0o600))

	err := WriteFileFor(filepath.Join(parent, "token"), []byte("token"), "doesnotexist")
	must.ErrorContains(t, err, "unknown user doesnotexist")
	must.ErrorContains(t, err, "not a directory")
}
