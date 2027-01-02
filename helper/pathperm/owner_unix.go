// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package pathperm

import (
	"io/fs"
	"syscall"
)

// Owner returns the ID of the user who owns the file info describes, or false
// when the info holds no owner.
func Owner(info fs.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
