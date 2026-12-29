// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
)

func TestStageBinary(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	runtimeDir := filepath.Join(t.TempDir(), "admission")

	staged, err := stageBinary(pluginDir, "controller", sum, runtimeDir, "mine")
	must.NoError(t, err)
	t.Cleanup(func() { removeStagedBinary(staged) })

	must.Eq(t, sum, staged.SHA256)
	resolved, err := filepath.EvalSymlinks(filepath.Join(pluginDir, "controller"))
	must.NoError(t, err)
	must.Eq(t, resolved, staged.Source)
	must.Eq(t, "mine", filepath.Base(staged.Path))

	// The copy runs, so it is the copy that has to be unwritable, and the
	// directory above it has to let another user walk in.
	info, err := os.Stat(staged.Path)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o555), info.Mode().Perm())

	dirInfo, err := os.Stat(staged.Dir)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o755), dirInfo.Mode().Perm())
}

func TestStageBinary_Problems(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	must.NoError(t, os.Mkdir(filepath.Join(pluginDir, "adirectory"), 0o755))

	cases := []struct {
		name   string
		plugin string
		want   string
	}{
		{
			name:   "checksum mismatch",
			plugin: "controller",
			want:   "does not match its configured sha256",
		},
		{
			name:   "not in the plugin directory",
			plugin: "../controller",
			want:   "is not a file name",
		},
		{
			name:   "missing",
			plugin: "nosuchthing",
			want:   "no such file or directory",
		},
		{
			name:   "not a regular file",
			plugin: "adirectory",
			want:   "not a regular file",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			want := sum
			if tc.name == "checksum mismatch" {
				want = "0000000000000000000000000000000000000000000000000000000000000000"
			}
			runtimeDir := filepath.Join(t.TempDir(), "admission")

			staged, err := stageBinary(pluginDir, tc.plugin, want, runtimeDir, "mine")
			must.Nil(t, staged)
			must.ErrorContains(t, err, tc.want)

			// A failure never leaves an executable behind for a later start to
			// find and run.
			entries, readErr := os.ReadDir(runtimeDir)
			if readErr == nil {
				must.SliceEmpty(t, entries)
			}
		})
	}
}

func TestStageBinary_ChecksumMismatchIsIdentifiable(t *testing.T) {
	ci.Parallel(t)

	pluginDir, _ := testPluginDir(t, "controller")
	_, err := stageBinary(pluginDir, "controller",
		"0000000000000000000000000000000000000000000000000000000000000000",
		filepath.Join(t.TempDir(), "admission"), "mine")
	must.True(t, errors.Is(err, ErrChecksumMismatch))
}

func TestStageBinary_IsOfTheOpenFile(t *testing.T) {
	ci.Parallel(t)

	// The source is replaced after it has been opened and read. The copy, and
	// so what would be executed, is still the file that was hashed.
	pluginDir, sum := testPluginDir(t, "controller")
	runtimeDir := filepath.Join(t.TempDir(), "admission")

	staged, err := stageBinary(pluginDir, "controller", sum, runtimeDir, "mine")
	must.NoError(t, err)
	t.Cleanup(func() { removeStagedBinary(staged) })

	must.NoError(t, os.WriteFile(filepath.Join(pluginDir, "controller"),
		[]byte("not a binary at all"), 0o755))

	copied, err := os.ReadFile(staged.Path)
	must.NoError(t, err)
	must.Greater(t, len("not a binary at all"), len(copied))
}

func TestClearRuntimeDir(t *testing.T) {
	ci.Parallel(t)

	dir := t.TempDir()
	must.NoError(t, os.MkdirAll(filepath.Join(dir, "left", "over"), 0o755))
	must.NoError(t, os.WriteFile(filepath.Join(dir, "stray"), []byte("x"), 0o400))

	must.NoError(t, clearRuntimeDir(dir))
	entries, err := os.ReadDir(dir)
	must.NoError(t, err)
	must.SliceEmpty(t, entries)

	// A directory that was never made is not a problem.
	must.NoError(t, clearRuntimeDir(filepath.Join(dir, "nothing", "here")))
}

// TestStageBinary_ReachableByAnotherUser checks that every directory down to a
// staged copy can be walked into by the user a controller runs as, and that
// none of them can be written by anyone but the agent. Without this the `user`
// setting cannot work: the plugin process could not reach its own binary.
func TestStageBinary_ReachableByAnotherUser(t *testing.T) {
	ci.Parallel(t)

	pluginDir, sum := testPluginDir(t, "controller")
	runtimeDir := filepath.Join(t.TempDir(), "admission")

	staged, err := stageBinary(pluginDir, "controller", sum, runtimeDir, "controller")
	must.NoError(t, err)
	t.Cleanup(func() { removeStagedBinary(staged) })

	for _, path := range []string{runtimeDir, staged.Dir, staged.Path} {
		info, err := os.Stat(path)
		must.NoError(t, err)
		mode := info.Mode().Perm()

		// Reachable: the execute bit for others, which on a directory is the
		// right to walk into it and on the copy the right to run it.
		must.NotEq(t, os.FileMode(0), mode&0o001,
			must.Sprintf("%s has mode %04o, which another user cannot enter or execute", path, mode))

		// Not writable by anyone else.
		must.Eq(t, os.FileMode(0), mode&0o022,
			must.Sprintf("%s has mode %04o, which someone else can write", path, mode))
	}

	// The runtime directory is not listable, so one controller's user cannot
	// see another controller's staging directory.
	info, err := os.Stat(runtimeDir)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o711), info.Mode().Perm())
}

// TestEnsureRuntimeDir_FixesAnUnreachableDirectory covers the upgrade: a
// directory an older agent left at 0700 is made reachable rather than leaving
// every controller with a user unable to start.
func TestEnsureRuntimeDir_FixesAnUnreachableDirectory(t *testing.T) {
	ci.Parallel(t)

	runtimeDir := filepath.Join(t.TempDir(), "admission")
	must.NoError(t, os.MkdirAll(runtimeDir, 0o700))
	must.NoError(t, ensureRuntimeDir(runtimeDir))

	info, err := os.Stat(runtimeDir)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o711), info.Mode().Perm())
}
