// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !linux

package sdnotify

// monotonicUsec reports no value: systemd only runs on Linux.
func monotonicUsec() (int64, bool) {
	return 0, false
}
