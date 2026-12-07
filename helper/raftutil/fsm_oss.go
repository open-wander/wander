// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

//go:build !ent

package raftutil

import "github.com/open-wander/wander/nomad/state"

func insertEnterpriseState(m map[string][]any, state *state.StateStore) {
}
