// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build windows

package execplugin

import (
	"io/fs"
	"os/exec"
	"syscall"
)

// execBitMeaningful is false on Windows: the execute bit does not exist, so
// no external plugins are discovered there.
const execBitMeaningful = false

// owner reports no owner on Windows, where no plugin is ever discovered.
// Callers that need one treat the file as untrusted.
func owner(fs.FileInfo) (int, bool) {
	return 0, false
}

// configureProcess keeps the default kill behaviour on Windows, where no
// plugin is ever discovered.
func configureProcess(cmd *exec.Cmd, stop syscall.Signal) {}
