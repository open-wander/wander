// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build windows

package pathperm

import "io/fs"

// Owner reports no owner on Windows, where the Unix mode and owner of a file
// say nothing. A caller that needs one treats the file as untrusted.
func Owner(fs.FileInfo) (int, bool) {
	return 0, false
}
