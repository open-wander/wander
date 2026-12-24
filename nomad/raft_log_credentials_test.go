// Copyright (c) The Wander Authors
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"testing"
	"time"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// raftCommands returns every command in the server's in-memory Raft log.
func raftCommands(t *testing.T, s *Server) []*raft.Log {
	t.Helper()
	must.NotNil(t, s.raftInmem)

	first, err := s.raftInmem.FirstIndex()
	must.NoError(t, err)
	last, err := s.raftInmem.LastIndex()
	must.NoError(t, err)

	var out []*raft.Log
	for i := first; i <= last; i++ {
		log := new(raft.Log)
		must.NoError(t, s.raftInmem.GetLog(i, log))
		if log.Type == raft.LogCommand {
			out = append(out, log)
		}
	}
	return out
}

func TestRaftLog_NoCallerCredentials(t *testing.T) {
	ci.Parallel(t)

	s1, root, cleanupS1 := TestACLServer(t, nil)
	defer cleanupS1()
	codec := rpcClient(t, s1)
	testutil.WaitForLeader(t, s1.RPC)

	call := func(method string, req, resp any) {
		t.Helper()
		must.NoError(t, msgpackrpc.CallWithCodec(codec, method, req, resp), must.Sprint(method))
	}
	write := structs.WriteRequest{
		Region:    "global",
		Namespace: structs.DefaultNamespace,
		AuthToken: root.SecretID,
	}

	job := mock.Job()
	var jobResp structs.JobRegisterResponse
	call("Job.Register", &structs.JobRegisterRequest{Job: job, WriteRequest: write}, &jobResp)
	var deregResp structs.JobDeregisterResponse
	call("Job.Deregister", &structs.JobDeregisterRequest{JobID: job.ID, WriteRequest: write}, &deregResp)

	node := mock.Node()
	var nodeResp structs.NodeUpdateResponse
	call("Node.Register", &structs.NodeRegisterRequest{Node: node, WriteRequest: write}, &nodeResp)
	call("Node.UpdateStatus", &structs.NodeUpdateStatusRequest{
		NodeID: node.ID,
		Status: structs.NodeStatusDisconnected,
		WriteRequest: structs.WriteRequest{
			Region:    "global",
			AuthToken: node.SecretID,
		},
	}, &nodeResp)

	var drainResp structs.NodeDrainUpdateResponse
	call("Node.UpdateDrain", &structs.NodeUpdateDrainRequest{
		NodeID:        node.ID,
		DrainStrategy: &structs.DrainStrategy{DrainSpec: structs.DrainSpec{Deadline: time.Hour}},
		WriteRequest:  write,
	}, &drainResp)

	var policyResp structs.GenericResponse
	call("ACL.UpsertPolicies", &structs.ACLPolicyUpsertRequest{
		Policies:     []*structs.ACLPolicy{mock.ACLPolicy()},
		WriteRequest: write,
	}, &policyResp)

	variable := mock.Variable()
	variable.Namespace = structs.DefaultNamespace
	var varResp structs.VariablesApplyResponse
	call("Variables.Apply", &structs.VariablesApplyRequest{
		Op:           structs.VarOpSet,
		Var:          variable,
		WriteRequest: write,
	}, &varResp)

	// Objects for a forced garbage collection to remove, so that the core
	// scheduler writes with the leader's own token.
	store := s1.fsm.State()
	deadJob := mock.Job()
	deadJob.Type = structs.JobTypeBatch
	deadJob.Stop = true
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 2000, nil, deadJob))
	eval := mock.Eval()
	eval.Status = structs.EvalStatusComplete
	eval.JobID = deadJob.ID
	must.NoError(t, store.UpsertEvals(structs.MsgTypeTestSetup, 2001, []*structs.Evaluation{eval}))
	downNode := mock.Node()
	downNode.Status = structs.NodeStatusDown
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 2002, downNode))

	var gcResp structs.GenericResponse
	call("System.GarbageCollect", &structs.GenericRequest{
		QueryOptions: structs.QueryOptions{Region: "global", AuthToken: root.SecretID},
	}, &gcResp)

	// Node collection is the last step of a forced collection
	testutil.WaitForResult(func() (bool, error) {
		n, err := store.NodeByID(nil, downNode.ID)
		return n == nil, err
	}, func(err error) {
		t.Fatalf("node was not garbage collected: %v", err)
	})

	leaderACL := s1.getLeaderAcl()
	must.NotEq(t, "", leaderACL)

	seen := map[structs.MessageType]bool{}
	for _, log := range raftCommands(t, s1) {
		msgType := structs.MessageType(log.Data[0])
		seen[msgType] = true

		// Every server resolves the drain token when applying the entry
		if msgType == structs.NodeUpdateDrainRequestType {
			continue
		}

		if bytes.Contains(log.Data, []byte(root.SecretID)) {
			t.Errorf("caller token in raft entry %d of type %d", log.Index, msgType)
		}
		if bytes.Contains(log.Data, []byte(leaderACL)) {
			t.Errorf("leader token in raft entry %d of type %d", log.Index, msgType)
		}
		// Registration is what stores the node's secret
		if msgType != structs.NodeRegisterRequestType &&
			bytes.Contains(log.Data, []byte(node.SecretID)) {
			t.Errorf("node secret in raft entry %d of type %d", log.Index, msgType)
		}
	}

	for _, want := range []structs.MessageType{
		structs.JobRegisterRequestType,
		structs.JobDeregisterRequestType,
		structs.NodeUpdateStatusRequestType,
		structs.NodeUpdateDrainRequestType,
		structs.ACLPolicyUpsertRequestType,
		structs.VarApplyStateRequestType,
		structs.JobBatchDeregisterRequestType,
		structs.EvalDeleteRequestType,
		structs.NodeBatchDeregisterRequestType,
	} {
		must.True(t, seen[want], must.Sprintf("no raft entry of type %d", want))
	}
}

func TestLeader_CancelCancelableEvals_DropsLeaderACL(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
		c.EvalReapCancelableInterval = time.Hour
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)
	testutil.WaitForResult(func() (bool, error) {
		return s1.evalBroker.Enabled(), nil
	}, func(error) {
		t.Fatal("eval broker was not enabled")
	})

	// Three evaluations for one job: acking the first leaves the newest of the
	// others ready and makes the remaining one cancelable. The type is one no
	// scheduler worker dequeues, so only the test takes them off the queue.
	const queue = "cancel-test"
	secret := uuid.Generate()
	evals := make([]*structs.Evaluation, 3)
	for i := range evals {
		eval := mock.Eval()
		eval.Type = queue
		eval.JobID = structs.CoreJobEvalGC
		eval.LeaderACL = secret
		eval.ModifyIndex = uint64(100 + i)
		evals[i] = eval
		s1.evalBroker.Enqueue(eval)
	}

	eval, token, err := s1.evalBroker.Dequeue([]string{queue}, time.Second)
	must.NoError(t, err)
	must.NotNil(t, eval)
	must.NoError(t, s1.evalBroker.Ack(eval.ID, token))
	must.Eq(t, 1, s1.evalBroker.Stats().TotalCancelable)

	must.NoError(t, cancelCancelableEvals(s1))

	var cancelled int
	for _, e := range evals {
		out, err := s1.fsm.State().EvalByID(nil, e.ID)
		must.NoError(t, err)
		if out == nil {
			continue
		}
		cancelled++
		must.Eq(t, structs.EvalStatusCancelled, out.Status)
		must.Eq(t, "", out.LeaderACL)

		logged := evalUpdateFromRaft(t, s1, e.ID)
		must.NotNil(t, logged)
		must.Eq(t, "", logged.LeaderACL)
	}
	must.Eq(t, 1, cancelled)

	for _, log := range raftCommands(t, s1) {
		must.False(t, bytes.Contains(log.Data, []byte(secret)),
			must.Sprintf("leader token in raft entry %d", log.Index))
	}
}
