// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package execplugin

import (
	"io/fs"
	"os/exec"
	"syscall"
)

// execBitMeaningful reports whether the file mode execute bit decides if a
// file is a runnable plugin.
const execBitMeaningful = true

// owner returns the ID of the user who owns the file info describes, or false
// when the info holds no owner.
func owner(info fs.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// configureProcess puts the plugin in its own process group and makes
// cancellation send stop to the whole group, so a shell plugin's children
// cannot outlive the deadline.
func configureProcess(cmd *exec.Cmd, stop syscall.Signal) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, stop)
	}
}
