// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

//go:fix inline
func intToPtr(v int) *int {
	return new(v)
}
