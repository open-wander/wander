// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package pathperm

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shoenig/test/must"
)

// TestCheckTree_TempDir is the case every test of a plugin directory depends
// on: a directory under the system temporary directory passes, even though
// that directory is world-writable, because it has the sticky bit and the
// entry below it belongs to the agent's user.
func TestCheckTree_TempDir(t *testing.T) {
	t.Parallel()

	must.NoError(t, CheckTree(t.TempDir()))
}

func TestCheckTree_Empty(t *testing.T) {
	t.Parallel()

	must.ErrorContains(t, CheckTree(""), "no directory to check")
}

func TestCheckTree_Missing(t *testing.T) {
	t.Parallel()

	must.Error(t, CheckTree(filepath.Join(t.TempDir(), "absent")))
}

func TestCheckTree_NotADirectory(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "file")
	must.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
	must.ErrorContains(t, CheckTree(file), "is not a directory")
}

// TestCheckTree_WritableDirectory covers the reason the walk exists: a
// directory anyone may write can be replaced as a whole, whatever the mode of
// what is inside it says.
func TestCheckTree_WritableDirectory(t *testing.T) {
	t.Parallel()

	cases := map[string]os.FileMode{
		"writable by the group":                  0o775,
		"writable by others":                     0o757,
		"writable by everyone":                   0o777,
		"writable by all, no execute for others": 0o776,
	}

	for name, mode := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "plugins")
			must.NoError(t, os.Mkdir(dir, 0o755))
			must.NoError(t, os.Chmod(dir, mode))

			err := CheckTree(dir)
			must.ErrorContains(t, err, "writable by group or others")
			must.ErrorContains(t, err, dir)
		})
	}
}

// TestCheckTree_WritableParent checks the directory above, which is the one an
// attacker with write access to /opt would use.
func TestCheckTree_WritableParent(t *testing.T) {
	t.Parallel()

	parent := filepath.Join(t.TempDir(), "opt")
	must.NoError(t, os.Mkdir(parent, 0o755))
	dir := filepath.Join(parent, "plugins")
	must.NoError(t, os.Mkdir(dir, 0o755))
	must.NoError(t, CheckTree(dir))

	must.NoError(t, os.Chmod(parent, 0o777))
	err := CheckTree(dir)
	must.ErrorContains(t, err, "writable by group or others")
	must.ErrorContains(t, err, parent)
}

// TestCheckTree_StickyParent checks the exception: a world-writable directory
// with the sticky bit cannot have the entry below it renamed or replaced, so it
// is as safe as one nobody else can write.
func TestCheckTree_StickyParent(t *testing.T) {
	t.Parallel()

	parent := filepath.Join(t.TempDir(), "shared")
	must.NoError(t, os.Mkdir(parent, 0o755))
	dir := filepath.Join(parent, "plugins")
	must.NoError(t, os.Mkdir(dir, 0o755))

	must.NoError(t, os.Chmod(parent, 0o777|os.ModeSticky))
	must.NoError(t, CheckTree(dir))

	// Without the sticky bit the same mode is refused.
	must.NoError(t, os.Chmod(parent, 0o777))
	must.ErrorContains(t, CheckTree(dir), "writable by group or others")
}

// TestCheckTree_StickySymlinkedChild checks that the sticky bit exception
// judges the entry below by its own owner. A symlink under a world-writable
// sticky directory is protected from replacement by whoever owns the link, not
// by whoever owns the directory it points at, so that is the owner the
// exception has to read. A link the agent's own user owns is still accepted,
// which is what a temporary directory in a test looks like.
func TestCheckTree_StickySymlinkedChild(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	real := filepath.Join(root, "real")
	must.NoError(t, os.Mkdir(real, 0o755))

	shared := filepath.Join(root, "shared")
	must.NoError(t, os.Mkdir(shared, 0o755))
	link := filepath.Join(shared, "plugins")
	must.NoError(t, os.Symlink(real, link))
	must.NoError(t, os.Chmod(shared, 0o777|os.ModeSticky))

	must.NoError(t, CheckTree(link))
}

// TestOwner_SymlinkReportsTheLinkNotItsTarget pins the difference the sticky
// bit exception rests on. A symlink can point at a directory root owns while
// the link itself, which is the entry the sticky bit protects, belongs to
// somebody else entirely.
func TestOwner_SymlinkReportsTheLinkNotItsTarget(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root owns both the link and the target, so there is nothing to tell apart")
	}

	link := filepath.Join(t.TempDir(), "link")
	must.NoError(t, os.Symlink("/usr", link))

	target, err := os.Stat(link)
	must.NoError(t, err)
	entry, err := os.Lstat(link)
	must.NoError(t, err)

	targetUID, ok := Owner(target)
	must.True(t, ok)
	must.Eq(t, 0, targetUID)

	entryUID, ok := Owner(entry)
	must.True(t, ok)
	must.Eq(t, os.Geteuid(), entryUID)
}

// TestCheckTree_StickyLeaf checks that the sticky bit does not excuse the
// plugin directory itself. Nothing below it is protected, so anyone who may
// write it may add a binary.
func TestCheckTree_StickyLeaf(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "plugins")
	must.NoError(t, os.Mkdir(dir, 0o755))
	must.NoError(t, os.Chmod(dir, 0o777|os.ModeSticky))

	must.ErrorContains(t, CheckTree(dir), "writable by group or others")
}

// TestCheckTree_SymlinkedPath checks that a path reached through a symlink is
// checked on both sides, and that the symlink itself is not judged by its own
// mode, which means nothing on most systems.
func TestCheckTree_SymlinkedPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	real := filepath.Join(root, "real")
	must.NoError(t, os.Mkdir(real, 0o755))
	plugins := filepath.Join(real, "plugins")
	must.NoError(t, os.Mkdir(plugins, 0o755))

	link := filepath.Join(root, "link")
	must.NoError(t, os.Symlink(real, link))

	viaLink := filepath.Join(link, "plugins")
	must.NoError(t, CheckTree(viaLink))

	// A problem behind the symlink is found through it.
	must.NoError(t, os.Chmod(real, 0o777))
	must.ErrorContains(t, CheckTree(viaLink), "writable by group or others")
}

// TestCheckTree_SymlinkedPathWritableOnTheConfiguredSide checks the other
// direction: a directory on the configured path that is writable is refused
// even when the resolved path is safe.
func TestCheckTree_SymlinkedPathWritableOnTheConfiguredSide(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	safe := filepath.Join(root, "safe")
	must.NoError(t, os.Mkdir(safe, 0o755))
	must.NoError(t, os.Mkdir(filepath.Join(safe, "plugins"), 0o755))

	loose := filepath.Join(root, "loose")
	must.NoError(t, os.Mkdir(loose, 0o755))
	link := filepath.Join(loose, "link")
	must.NoError(t, os.Symlink(filepath.Join(safe, "plugins"), link))
	must.NoError(t, os.Chmod(loose, 0o777))

	must.ErrorContains(t, CheckTree(link), "writable by group or others")
}

func TestCheckFile(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "plugins")
	must.NoError(t, os.Mkdir(dir, 0o755))
	plugin := filepath.Join(dir, "nacp")
	must.NoError(t, os.WriteFile(plugin, []byte("#!/bin/sh\n"), 0o755))

	must.NoError(t, CheckFile(plugin))

	must.NoError(t, os.Chmod(plugin, 0o777))
	must.ErrorContains(t, CheckFile(plugin), "writable by group or others")

	must.NoError(t, os.Chmod(plugin, 0o755))
	must.NoError(t, CheckFile(plugin))

	// A directory is not a plugin.
	must.ErrorContains(t, CheckFile(dir), "is not a regular file")

	must.Error(t, CheckFile(filepath.Join(dir, "absent")))
}

// TestCheckFile_WritableDirectory checks that a safe binary in an unsafe
// directory is refused: anyone who can write the directory can replace the
// binary.
func TestCheckFile_WritableDirectory(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "plugins")
	must.NoError(t, os.Mkdir(dir, 0o755))
	plugin := filepath.Join(dir, "nacp")
	must.NoError(t, os.WriteFile(plugin, []byte("#!/bin/sh\n"), 0o755))
	must.NoError(t, os.Chmod(dir, 0o777))

	must.ErrorContains(t, CheckFile(plugin), "writable by group or others")
}

func TestWithin(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	plugin := filepath.Join(dir, "nacp")
	must.NoError(t, os.WriteFile(plugin, []byte("x"), 0o755))

	resolved, err := Within(dir, "nacp")
	must.NoError(t, err)
	must.StrHasSuffix(t, "nacp", resolved)

	// A name that is a path is not a name.
	_, err = Within(dir, "sub/nacp")
	must.ErrorContains(t, err, "is not a file name")
	_, err = Within(dir, "../nacp")
	must.ErrorContains(t, err, "is not a file name")
	_, err = Within(dir, "..")
	must.ErrorContains(t, err, "is not a file name")

	// A symlink that stays inside is fine.
	must.NoError(t, os.Symlink(plugin, filepath.Join(dir, "inside")))
	_, err = Within(dir, "inside")
	must.NoError(t, err)

	// A symlink that leaves is refused.
	outside := filepath.Join(t.TempDir(), "elsewhere")
	must.NoError(t, os.WriteFile(outside, []byte("x"), 0o755))
	must.NoError(t, os.Symlink(outside, filepath.Join(dir, "escape")))
	_, err = Within(dir, "escape")
	must.ErrorContains(t, err, "points outside")

	// A dangling symlink is refused rather than resolved to nothing.
	must.NoError(t, os.Symlink(filepath.Join(dir, "absent"), filepath.Join(dir, "dangling")))
	_, err = Within(dir, "dangling")
	must.Error(t, err)

	_, err = Within(dir, "absent")
	must.Error(t, err)
}

// TestWithin_SymlinkedDir checks that a plugin directory reached through a
// symlink does not make every name in it look like an escape.
func TestWithin_SymlinkedDir(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	real := filepath.Join(root, "real")
	must.NoError(t, os.Mkdir(real, 0o755))
	must.NoError(t, os.WriteFile(filepath.Join(real, "nacp"), []byte("x"), 0o755))

	link := filepath.Join(root, "link")
	must.NoError(t, os.Symlink(real, link))

	// The whole path is resolved, so on a system where the temporary
	// directory is itself behind a symlink (/var to /private/var on macOS) the
	// expectation has to be resolved too.
	realResolved, err := filepath.EvalSymlinks(real)
	must.NoError(t, err)

	resolved, err := Within(link, "nacp")
	must.NoError(t, err)
	must.Eq(t, filepath.Join(realResolved, "nacp"), resolved)
}

func TestTrustedOwner(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "file")
	must.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
	info, err := os.Stat(file)
	must.NoError(t, err)
	must.True(t, TrustedOwner(info))

	// Root owns the system temporary directory's parent on every platform the
	// agent runs a plugin on, which is the other half of the rule.
	rootInfo, err := os.Stat("/")
	must.NoError(t, err)
	must.True(t, TrustedOwner(rootInfo))
}
