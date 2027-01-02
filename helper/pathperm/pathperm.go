// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Path Permission Checks
//
// Project: Wander
//
// Decides whether a file the agent is about to trust can be changed by anyone
// else. A plugin binary is only as safe as the least safe directory above it:
// an attacker who can write to /opt can replace /opt/wander/admission as a
// whole, whatever the mode of the binary inside it says. The checks here walk
// the whole path, as OpenSSH's StrictModes does.
// -------------------------------------------------------------------------------

// Package pathperm reports whether a path the agent trusts can be changed by
// anyone other than root or the agent's own user.
package pathperm

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// TrustedOwner reports whether root or the agent's own user owns the file info
// describes. A file whose owner cannot be read is not trusted.
func TrustedOwner(info fs.FileInfo) bool {
	uid, ok := Owner(info)
	return ok && (uid == 0 || uid == os.Geteuid())
}

// writableByOthers reports whether anyone but the owner may write to the file
// info describes.
func writableByOthers(info fs.FileInfo) bool {
	return info.Mode().Perm()&0o022 != 0
}

// CheckFile reports whether a file the agent is about to read or run can be
// changed by anyone else. It checks the file and every directory above it.
//
// The file itself must be a regular file owned by root or the agent's user and
// writable by nobody else. A symlink is followed: what matters is the file that
// would be read, not the name used to reach it.
func CheckFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if err := checkEntry(path, info); err != nil {
		return err
	}
	return CheckTree(filepath.Dir(path))
}

// CheckTree reports whether a directory the agent trusts, or any directory
// above it up to the root, can be changed by anyone else. Each must be owned by
// root or the agent's user and be writable by nobody else.
//
// A directory that others may write is accepted when it has the sticky bit, as
// /tmp does, and the entry below it on the path is owned by root or the agent's
// user. The sticky bit stops other users from renaming or replacing that entry,
// which is the whole point of the walk, so such a directory is as safe as one
// they cannot write at all. This is what lets a test put a plugin directory
// under a temporary directory without a switch that weakens production.
//
// Symlinks are resolved and both paths are walked, because either one can be
// the way an attacker reaches the directory. A symlink is never judged by its
// own mode: a symlink's mode means nothing on most systems, and the directory
// it points at is what gets read. Its own owner does matter under a sticky
// directory, because that is whom the sticky bit lets replace the entry.
func CheckTree(dir string) error {
	if dir == "" {
		return fmt.Errorf("no directory to check")
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}
	if err := walkUp(abs); err != nil {
		return err
	}

	// EvalSymlinks fails on a path that does not exist, which walkUp has
	// already reported for the configured path.
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("resolving symlinks of %s: %w", abs, err)
	}
	if resolved == abs {
		return nil
	}
	return walkUp(resolved)
}

// walkUp checks a directory and every directory above it, from the bottom up,
// so that the error names the closest problem rather than the root.
func walkUp(dir string) error {
	// child is the entry one level below the directory being checked, which
	// the sticky bit exception needs, read as the entry itself rather than as
	// what it points at.
	var child string
	var childInfo fs.FileInfo

	for {
		// Stat, not Lstat: a symlink on the path is judged by what it points
		// at, since that is the directory that gets read.
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}

		if err := checkDir(dir, info, child, childInfo); err != nil {
			return err
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}

		// Lstat, not Stat: the parent's sticky bit protects this entry from
		// being renamed or replaced by whoever owns the entry, and for a
		// symlink that is the owner of the link rather than of the directory
		// at the end of it. Judging it by the target would accept a link an
		// untrusted user can retarget just because it currently points
		// somewhere safe.
		entry, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		child, childInfo = dir, entry
		dir = parent
	}
}

// checkDir applies the rules to one directory on the walk.
func checkDir(dir string, info fs.FileInfo, child string, childInfo fs.FileInfo) error {
	if writableByOthers(info) {
		if info.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("%s is writable by group or others (mode %s)", dir, info.Mode().Perm())
		}
		// The sticky bit only protects the entry below from being renamed or
		// replaced. It says nothing when there is no entry below, which is the
		// case for the plugin directory itself.
		if childInfo == nil {
			return fmt.Errorf("%s is writable by group or others (mode %s)", dir, info.Mode().Perm())
		}
		if !TrustedOwner(childInfo) {
			return fmt.Errorf("%s is writable by group or others and %s is not owned by root or the agent's user",
				dir, child)
		}
		// The sticky bit protects the entry below, so the owner of this
		// directory does not have to be trusted.
		return nil
	}
	if !TrustedOwner(info) {
		return fmt.Errorf("%s is not owned by root or the agent's user", dir)
	}
	return nil
}

// checkEntry applies the file rules: owned by root or the agent's user and
// writable by nobody else. A file has no sticky bit exception, because nothing
// protects its contents from its own writers.
func checkEntry(path string, info fs.FileInfo) error {
	if writableByOthers(info) {
		return fmt.Errorf("%s is writable by group or others (mode %s)", path, info.Mode().Perm())
	}
	if !TrustedOwner(info) {
		return fmt.Errorf("%s is not owned by root or the agent's user", path)
	}
	return nil
}

// Within resolves name inside dir and reports the resolved path, refusing a
// name that leaves dir through a symlink or a path separator. Both sides are
// resolved first, so a dir that is itself reached through a symlink does not
// make every name in it look like an escape.
func Within(dir, name string) (string, error) {
	if name != filepath.Base(name) || name == "." || name == ".." {
		return "", fmt.Errorf("%q is not a file name", name)
	}

	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", dir, err)
	}
	path := filepath.Join(resolvedDir, name)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if resolved != path {
		prefix := resolvedDir + string(os.PathSeparator)
		if !strings.HasPrefix(resolved, prefix) {
			return "", fmt.Errorf("%s points outside %s", path, resolvedDir)
		}
	}
	return resolved, nil
}
