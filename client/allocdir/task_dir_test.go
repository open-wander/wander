// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package allocdir

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/shoenig/test/must"
)

// Test that building a chroot will skip nonexistent directories.
func TestTaskDir_EmbedNonexistent(t *testing.T) {
	ci.Parallel(t)

	tmp := t.TempDir()

	d := NewAllocDir(testlog.HCLogger(t), tmp, "test")
	defer d.Destroy()
	td := d.NewTaskDir(t1.Name)
	if err := d.Build(); err != nil {
		t.Fatalf("Build() failed: %v", err)
	}

	fakeDir := "/foobarbaz"
	mapping := map[string]string{fakeDir: fakeDir}
	if err := td.embedDirs(context.Background(), mapping); err != nil {
		t.Fatalf("embedDirs(%v) should should skip %v since it does not exist", mapping, fakeDir)
	}
}

// Test that building a chroot copies files from the host into the task dir.
func TestTaskDir_EmbedDirs(t *testing.T) {
	ci.Parallel(t)

	tmp := t.TempDir()

	d := NewAllocDir(testlog.HCLogger(t), tmp, "test")
	defer d.Destroy()
	td := d.NewTaskDir(t1.Name)
	if err := d.Build(); err != nil {
		t.Fatalf("Build() failed: %v", err)
	}

	// Create a fake host directory, with a file, and a subfolder that contains
	// a file.
	host := t.TempDir()

	subDirName := "subdir"
	subDir := filepath.Join(host, subDirName)
	if err := os.MkdirAll(subDir, 0777); err != nil {
		t.Fatalf("Failed to make subdir %v: %v", subDir, err)
	}

	file := "foo"
	subFile := "bar"
	if err := os.WriteFile(filepath.Join(host, file), []byte{'a'}, 0777); err != nil {
		t.Fatalf("Couldn't create file in host dir %v: %v", host, err)
	}

	if err := os.WriteFile(filepath.Join(subDir, subFile), []byte{'a'}, 0777); err != nil {
		t.Fatalf("Couldn't create file in host subdir %v: %v", subDir, err)
	}

	// Create mapping from host dir to task dir.
	taskDest := "bin/test/"
	mapping := map[string]string{host: taskDest}
	if err := td.embedDirs(context.Background(), mapping); err != nil {
		t.Fatalf("embedDirs(%v) failed: %v", mapping, err)
	}

	exp := []string{filepath.Join(td.Dir, taskDest, file), filepath.Join(td.Dir, taskDest, subDirName, subFile)}
	for _, f := range exp {
		if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("File %v not embedded: %v", f, err)
		}
	}
}

// cancelAfterCtx is a context that reports being cancelled once Err has been
// called more than remaining times, so that a test can stop a build at a known
// point.
type cancelAfterCtx struct {
	context.Context
	remaining int
}

func (c *cancelAfterCtx) Err() error {
	if c.remaining == 0 {
		return context.Canceled
	}
	c.remaining--
	return nil
}

// Test that a cancelled context stops the copy between two files, and that a
// second build completes the directory.
func TestTaskDir_EmbedDirs_Cancel(t *testing.T) {
	ci.Parallel(t)
	ci.SkipTestWithoutRootAccess(t)

	d := NewAllocDir(testlog.HCLogger(t), t.TempDir(), "test")
	defer d.Destroy()
	td := d.NewTaskDir(t1.Name)
	must.NoError(t, d.Build())

	host := t.TempDir()
	must.NoError(t, os.MkdirAll(filepath.Join(host, "subdir"), 0o755))
	files := []string{"a", "b", "c", "subdir/d", "subdir/e"}
	for _, f := range files {
		must.NoError(t, os.WriteFile(filepath.Join(host, f), []byte(f), 0o644))
	}

	embedded := func() int {
		n := 0
		for _, f := range files {
			if got, err := os.ReadFile(filepath.Join(td.Dir, "bin", f)); err == nil {
				must.Eq(t, f, string(got))
				n++
			}
		}
		return n
	}
	mapping := map[string]string{host: "bin"}

	// One check for the directory and one for each of the first two files.
	err := td.embedDirs(&cancelAfterCtx{Context: context.Background(), remaining: 3}, mapping)
	must.ErrorIs(t, err, context.Canceled)
	must.Eq(t, 2, embedded())

	must.NoError(t, td.embedDirs(context.Background(), mapping))
	must.Eq(t, len(files), embedded())
}

// Test that task dirs for image based isolation don't require root.
func TestTaskDir_NonRoot_Image(t *testing.T) {
	ci.Parallel(t)
	if os.Geteuid() == 0 {
		t.Skip("test should be run as non-root user")
	}
	tmp := t.TempDir()

	d := NewAllocDir(testlog.HCLogger(t), tmp, "test")
	defer d.Destroy()
	td := d.NewTaskDir(t1.Name)
	if err := d.Build(); err != nil {
		t.Fatalf("Build() failed: %v", err)
	}

	if err := td.Build(false, nil); err != nil {
		t.Fatalf("TaskDir.Build failed: %v", err)
	}
}

// Test that task dirs with no isolation don't require root.
func TestTaskDir_NonRoot(t *testing.T) {
	ci.Parallel(t)
	if os.Geteuid() == 0 {
		t.Skip("test should be run as non-root user")
	}

	tmp := t.TempDir()

	d := NewAllocDir(testlog.HCLogger(t), tmp, "test")
	defer d.Destroy()
	td := d.NewTaskDir(t1.Name)
	if err := d.Build(); err != nil {
		t.Fatalf("Build() failed: %v", err)
	}

	if err := td.Build(false, nil); err != nil {
		t.Fatalf("TaskDir.Build failed: %v", err)
	}

	// ${TASK_DIR}/alloc should not exist!
	if _, err := os.Stat(td.SharedTaskDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Expected a NotExist error for shared alloc dir in task dir: %q", td.SharedTaskDir)
	}
}
