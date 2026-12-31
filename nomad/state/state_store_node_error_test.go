// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

// A node that could not be stored must not be reported as registered.
func TestStateStore_UpsertNode_ReportsFailure(t *testing.T) {
	ci.Parallel(t)

	store := testStateStore(t)
	node := mock.Node()
	node.ID = ""

	must.Error(t, store.UpsertNode(structs.MsgTypeTestSetup, 1000, node))

	nodes, err := store.Nodes(nil)
	must.NoError(t, err)
	must.Nil(t, nodes.Next())
}
