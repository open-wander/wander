// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Plugin Binaries
//
// Project: Wander
//
// Puts the binary a controller runs beyond anyone else's reach before running
// it. The file that is hashed has to be the file that runs: hashing a path and
// then executing the path leaves a window in which the file can be swapped, so
// the server opens the binary once, copies the open file into a directory only
// it can write, hashes the copy and runs the copy.
// -------------------------------------------------------------------------------

package admission

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/open-wander/wander/helper/pathperm"
)

// maxPluginSize bounds a plugin binary. A controller is a small service; a file
// larger than this is a mistake or an attempt to fill the data directory.
const maxPluginSize = 512 * 1024 * 1024

// ErrChecksumMismatch is returned when the binary on disk is not the one the
// configuration names. It is a configuration error at start and a reason to
// keep the plugin stopped after a crash.
var ErrChecksumMismatch = errors.New("the plugin binary does not match its configured sha256")

// stagedBinary is a plugin binary the server has copied somewhere only it can
// write, and whose checksum it has verified. Path is what gets executed.
type stagedBinary struct {
	// Path is the copy, inside Dir.
	Path string

	// Dir is the directory holding this copy and nothing else. Each launch
	// gets its own, so that replacing a controller never writes over the file
	// a running process is executing, and so that the file keeps the
	// controller's name for the log.
	Dir string

	// Source is where the copy came from, for log lines and errors.
	Source string

	// SHA256 is the hex digest of the copy, which is the file that runs.
	SHA256 string
}

// stageBinary copies the plugin named by a controller into dstDir, verifies the
// copy against want, and returns the copy. A mismatch leaves no executable
// behind.
//
// The source is opened once and copied from the open file, so the bytes that
// are hashed are the bytes that were read. A swap of the source between this
// call and the exec therefore changes nothing: the copy is what runs, and
// nobody but the agent can write it.
func stageBinary(pluginDir, plugin, want, runtimeDir, name string) (*stagedBinary, error) {
	source, err := pathperm.Within(pluginDir, plugin)
	if err != nil {
		return nil, fmt.Errorf("plugin %q: %w", plugin, err)
	}

	// The source and every directory above it must be beyond anyone else's
	// reach, or the copy is of whatever an attacker last put there.
	if err := pathperm.CheckFile(source); err != nil {
		return nil, err
	}

	src, err := os.Open(source) // #nosec G304 -- a configured plugin name resolved inside plugin_dir and permission-checked above
	if err != nil {
		return nil, err
	}
	defer src.Close()

	info, err := src.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", source)
	}
	if info.Size() > maxPluginSize {
		return nil, fmt.Errorf("%s is %d bytes, above the %d byte limit for a plugin",
			source, info.Size(), maxPluginSize)
	}

	if err := ensureRuntimeDir(runtimeDir); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(runtimeDir, name+".")
	if err != nil {
		return nil, err
	}
	staged := &stagedBinary{
		Path:   filepath.Join(dir, name),
		Dir:    dir,
		Source: source,
	}
	defer func() {
		if staged.SHA256 == "" {
			removeStagedBinary(staged)
		}
	}()

	// A controller may run as another user, which has to be able to walk into
	// the directory and execute the copy but must never be able to change it.
	// #nosec G302 -- the copy has to be reachable by the user the controller runs as, and holds no secret: it is a copy of a file the operator put in plugin_dir
	if err := os.Chmod(dir, 0o755); err != nil {
		return nil, err
	}

	// #nosec G302,G304 -- the copy is what gets executed, by a user that is not the server's, and the path is one the server just made inside its own data directory
	dst, err := os.OpenFile(staged.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o555)
	if err != nil {
		return nil, err
	}
	defer dst.Close()

	digest := sha256.New()
	copied, err := io.Copy(io.MultiWriter(dst, digest), io.LimitReader(src, maxPluginSize+1))
	if err != nil {
		return nil, err
	}
	if copied > maxPluginSize {
		return nil, fmt.Errorf("%s grew past the %d byte limit for a plugin while it was read",
			source, maxPluginSize)
	}
	if err := dst.Sync(); err != nil {
		return nil, err
	}
	if err := dst.Close(); err != nil {
		return nil, err
	}

	got := hex.EncodeToString(digest.Sum(nil))
	if !strings.EqualFold(got, want) {
		return nil, fmt.Errorf("%w: %s is %s, not %s", ErrChecksumMismatch, source, got, want)
	}
	staged.SHA256 = got

	return staged, nil
}

// removeStagedBinary deletes a copy the server made, with the directory that
// held it. A failure is not worth reporting to the caller: a copy is only ever
// read by the server, and the runtime directory is emptied at start.
func removeStagedBinary(staged *stagedBinary) {
	if staged != nil && staged.Dir != "" {
		_ = os.RemoveAll(staged.Dir)
	}
}

// ensureRuntimeDir makes the directory the staged copies live in. A controller
// may run as another user, which has to be able to walk down to the copy and
// execute it, so the directory is traversable but not listable: that user can
// reach the staging directory it was told about and nothing else, and only the
// agent can write anything here. The mode is set even when the directory
// already exists, because an agent that ran before this left it unreachable.
func ensureRuntimeDir(runtimeDir string) error {
	// #nosec G301 -- a controller running as another user cannot reach its own binary without the execute bit, and the directory holds nothing but copies of files the operator put in plugin_dir
	if err := os.MkdirAll(runtimeDir, 0o711); err != nil {
		return err
	}
	// #nosec G302 -- as above: traversable by the user a controller runs as, writable only by the agent
	return os.Chmod(runtimeDir, 0o711)
}

// clearRuntimeDir empties the directory the server stages plugin copies in. A
// server that was killed leaves copies behind; they are of no use to the new
// process, which stages its own.
func clearRuntimeDir(runtimeDir string) error {
	entries, err := os.ReadDir(runtimeDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(runtimeDir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}
