// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build windows

package execplugin

import (
	"os/exec"
	"syscall"
)

// execBitMeaningful is false on Windows: the execute bit does not exist, so
// no external plugins are discovered there.
const execBitMeaningful = false

// configureProcess keeps the default kill behaviour on Windows, where no
// plugin is ever discovered.
func configureProcess(cmd *exec.Cmd, stop syscall.Signal) {}
