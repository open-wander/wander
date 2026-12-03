// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package file

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hashicorp/go-uuid"
)

// WriteAtomicWithPerms creates a temp file with specific permissions and then renames and
// moves it to the path.
func WriteAtomicWithPerms(path string, contents []byte, dirPerms, filePerms os.FileMode) error {
	return WriteAtomicWithOwner(path, contents, dirPerms, filePerms, -1)
}

// WriteAtomicWithOwner is WriteAtomicWithPerms that also gives the temp file to
// uid before it replaces path, unless uid is negative, so the file is never
// visible with the wrong owner.
func WriteAtomicWithOwner(path string, contents []byte, dirPerms, filePerms os.FileMode, uid int) error {
	return writeAtomic(hostFS{}, path, contents, dirPerms, filePerms, uid)
}

// WriteAtomicInRoot is WriteAtomicWithOwner for name inside root. Every step
// goes through root, so a symlink along name cannot place the file outside it.
func WriteAtomicInRoot(root *os.Root, name string, contents []byte, dirPerms, filePerms os.FileMode, uid int) error {
	return writeAtomic(root, name, contents, dirPerms, filePerms, uid)
}

// atomicFS holds the file operations an atomic write needs. *os.Root confines
// them to its directory, and hostFS runs them on the host filesystem.
type atomicFS interface {
	MkdirAll(name string, perm os.FileMode) error
	OpenFile(name string, flag int, perm os.FileMode) (*os.File, error)
	Chown(name string, uid, gid int) error
	Rename(oldname, newname string) error
	RemoveAll(name string) error
}

// hostFS runs atomicFS operations on the host filesystem without confinement.
type hostFS struct{}

// MkdirAll calls os.MkdirAll.
func (hostFS) MkdirAll(name string, perm os.FileMode) error { return os.MkdirAll(name, perm) }

// OpenFile calls os.OpenFile.
func (hostFS) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm) // #nosec G304 -- the path is the destination the caller chose
}

// Chown calls os.Chown.
func (hostFS) Chown(name string, uid, gid int) error { return os.Chown(name, uid, gid) }

// Rename calls os.Rename.
func (hostFS) Rename(oldname, newname string) error { return os.Rename(oldname, newname) }

// RemoveAll calls os.RemoveAll.
func (hostFS) RemoveAll(name string) error { return os.RemoveAll(name) }

// writeAtomic writes contents to a temp file beside name through fsys, gives it
// to uid unless uid is negative, and renames it over name.
func writeAtomic(fsys atomicFS, name string, contents []byte, dirPerms, filePerms os.FileMode, uid int) error {
	uuid, err := uuid.GenerateUUID()
	if err != nil {
		return err
	}
	tempName := fmt.Sprintf("%s-%s.tmp", name, uuid)

	if err := fsys.MkdirAll(filepath.Dir(name), dirPerms); err != nil {
		return err
	}

	fh, err := fsys.OpenFile(tempName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, filePerms)
	if err != nil {
		return err
	}
	defer func() { _ = fsys.RemoveAll(tempName) }()

	if _, err := fh.Write(contents); err != nil {
		_ = fh.Close()
		return err
	}
	// Commit the contents to disk before the rename makes them visible
	if err := fh.Sync(); err != nil {
		_ = fh.Close()
		return err
	}
	if err := fh.Close(); err != nil {
		return err
	}
	if uid >= 0 {
		if err := fsys.Chown(tempName, uid, -1); err != nil {
			return err
		}
	}
	return fsys.Rename(tempName, name)
}
