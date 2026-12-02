// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"errors"
	"testing"

	"github.com/hashicorp/raft"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

// typeByteSink is a snapshot sink that fails the Nth write of a single byte,
// which is how Persist writes the record type that precedes each table entry.
type typeByteSink struct {
	buf      bytes.Buffer
	failAt   int
	typeSeen int
	canceled bool
}

var errTypeByteWrite = errors.New("type byte write failed")

func (s *typeByteSink) ID() string    { return "typeByteSink" }
func (s *typeByteSink) Close() error  { return nil }
func (s *typeByteSink) Cancel() error { s.canceled = true; return nil }
func (s *typeByteSink) Write(p []byte) (int, error) {
	if len(p) == 1 {
		s.typeSeen++
		if s.typeSeen == s.failAt {
			return 0, errTypeByteWrite
		}
	}
	return s.buf.Write(p)
}

var _ raft.SnapshotSink = (*typeByteSink)(nil)

// TestFSM_Persist_TypeByteWriteError checks that a failed write of a record
// type byte aborts the snapshot instead of producing a stream that cannot be
// restored.
func TestFSM_Persist_TypeByteWriteError(t *testing.T) {
	ci.Parallel(t)

	fsm := testFSM(t)
	st := fsm.State()
	node := mock.Node()
	must.NoError(t, st.UpsertNode(structs.MsgTypeTestSetup, 1000, node))
	must.NoError(t, st.UpsertNodePools(structs.MsgTypeTestSetup, 1001, []*structs.NodePool{mock.NodePool()}))
	job := mock.Job()
	must.NoError(t, st.UpsertJob(structs.MsgTypeTestSetup, 1002, nil, job))
	eval := mock.Eval()
	eval.JobID = job.ID
	must.NoError(t, st.UpsertEvals(structs.MsgTypeTestSetup, 1003, []*structs.Evaluation{eval}))
	alloc := mock.Alloc()
	alloc.Job = job
	alloc.JobID = job.ID
	alloc.NodeID = node.ID
	must.NoError(t, st.UpsertAllocs(structs.MsgTypeTestSetup, 1004, []*structs.Allocation{alloc}))
	must.NoError(t, st.UpsertACLPolicies(structs.MsgTypeTestSetup, 1005, []*structs.ACLPolicy{mock.ACLPolicy()}))
	must.NoError(t, st.UpsertACLTokens(structs.MsgTypeTestSetup, 1006, []*structs.ACLToken{mock.ACLToken()}))

	persist := func(sink *typeByteSink) error {
		snap, err := fsm.Snapshot()
		must.NoError(t, err)
		defer snap.Release()
		return snap.Persist(sink)
	}

	// A sink that never fails counts the type bytes Persist writes.
	counter := &typeByteSink{}
	must.NoError(t, persist(counter))
	total := counter.typeSeen
	must.Greater(t, 8, total)

	// Some single byte writes come from the msgpack encoder, whose errors
	// are wrapped. The ones Persist issues itself must be returned as they are.
	direct := 0
	for n := 1; n <= total; n++ {
		sink := &typeByteSink{failAt: n}
		err := persist(sink)
		must.Error(t, err, must.Sprintf("failing single byte write %d of %d", n, total))
		if errors.Is(err, errTypeByteWrite) {
			direct++
		}
	}
	must.Greater(t, 8, direct)
}
