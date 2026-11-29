// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

const dhvTestWait = 30 * time.Second

// Force changes only the node-status check. It never lifts the ACL check, so a
// token without the delete capability is refused with force, and nothing is
// written or sent to a client.
func TestHostVolumeRemove_ForceKeepsACL(t *testing.T) {
	ci.Parallel(t)
	e := newDHVEnv(t, true)
	down := e.stateNode(structs.NodeStatusDown)
	denied := dhvSeedVolume("denied", "denied", down, structs.DynamicHostVolumeStateReady, structs.DynamicHostVolumeOriginPluginCreated)
	allowed := dhvSeedVolume("allowed", "allowed", down, structs.DynamicHostVolumeStateReady, structs.DynamicHostVolumeOriginPluginCreated)
	e.seedAll(denied, allowed)

	readOnly := mock.CreatePolicyAndToken(t, e.s.State(), 4000, "read-only",
		mock.NamespacePolicy("default", "", []string{acl.NamespaceCapabilityHostVolumeRead})).SecretID
	deleter := mock.CreatePolicyAndToken(t, e.s.State(), 4002, "deleter",
		mock.NamespacePolicy("default", "", []string{acl.NamespaceCapabilityHostVolumeDelete})).SecretID

	index, recs := e.snapshotTable()
	_, err := e.remove(dhvMethodDelete, readOnly, "default", denied.ID, true)
	must.EqError(t, err, structs.ErrPermissionDenied.Error())
	_, err = e.remove(dhvMethodDelete, "-", "default", denied.ID, true)
	must.EqError(t, err, structs.ErrPermissionDenied.Error())
	e.mustUnchanged(index, recs)
	e.mustCounts(0, 0)

	// The same force call succeeds for a token that holds the capability, so
	// the refusal above is the ACL check and not the volume or the node.
	_, err = e.remove(dhvMethodDelete, deleter, "default", allowed.ID, true)
	must.NoError(t, err)
	must.Nil(t, e.get("default", allowed.ID))
	e.mustCounts(0, 0)
}

// removeTogether runs callers removals of one volume on real goroutines, which
// are released together, and returns the answers. When hold is not nil it is
// told once the volume is marked deleting and the winner waits for release; all
// the other answers are then collected before the winner is let go.
func (e *dhvEnv) removeTogether(id string, callers int, hold func() (reached <-chan struct{}, release func())) []error {
	e.t.Helper()
	start := make(chan struct{})
	answers := make(chan error, callers)
	for range callers {
		go func() {
			<-start
			_, err := e.remove(dhvMethodDelete, "", "default", id, false)
			answers <- err
		}()
	}
	close(start)

	var out []error
	wait := func(n int) {
		for range n {
			select {
			case err := <-answers:
				out = append(out, err)
			case <-time.After(dhvTestWait):
				e.t.Fatal("a delete was not answered in time")
			}
		}
	}
	if hold == nil {
		wait(callers)
		return out
	}
	reached, release := hold()
	select {
	case <-reached:
	case <-time.After(dhvTestWait):
		e.t.Fatal("no delete reached the marked state")
	}
	wait(callers - 1)
	release()
	wait(1)
	return out
}

func codeOf(err error) (int, string) {
	c, m, ok := structs.CodeFromRPCCodedErr(err)
	if !ok {
		return 0, ""
	}
	return c, m
}

// Many deletes of one volume at once give one lifecycle transition and one
// client call. The others are refused while it runs, and a repeat after it
// finished is a not-found.
func TestHostVolumeDelete_ConcurrentCallersOneTransition(t *testing.T) {
	ci.Parallel(t)

	const callers = 16
	check := func(t *testing.T, e *dhvEnv, vol *structs.DynamicHostVolume, answers []error, inFlightOnly bool) {
		t.Helper()
		must.Len(t, callers, answers)
		var ok, inFlight, gone int
		for _, err := range answers {
			code, msg := codeOf(err)
			switch {
			case err == nil:
				ok++
			case code == 409 && msg == "operation in progress":
				inFlight++
			case code == 404 && msg == "volume not found":
				gone++
			default:
				t.Fatalf("unexpected answer: %v", err)
			}
		}
		must.Eq(t, 1, ok, must.Sprint("exactly one delete succeeds"))
		if inFlightOnly {
			must.Eq(t, callers-1, inFlight)
			must.Eq(t, 0, gone)
		}
		must.Nil(t, e.get("default", vol.ID))
		e.mustCounts(1, 0)

		// The answer after settling is stable.
		for range 3 {
			_, err := e.remove(dhvMethodDelete, "", "default", vol.ID, false)
			mustCoded(t, err, 404, "volume not found")
		}
		e.mustCounts(1, 0)
	}

	t.Run("while the winner is held", func(t *testing.T) {
		e := newDHVEnv(t, false)
		vol := e.created("data")
		reached, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		e.s.dhvCoordinator.setHook(func(point string) {
			if point == "delete-marked" {
				once.Do(func() {
					close(reached)
					<-release
				})
			}
		})
		answers := e.removeTogether(vol.ID, callers, func() (<-chan struct{}, func()) {
			return reached, func() { close(release) }
		})
		check(t, e, vol, answers, true)
	})

	t.Run("free race", func(t *testing.T) {
		e := newDHVEnv(t, false)
		vol := e.created("data")
		check(t, e, vol, e.removeTogether(vol.ID, callers, nil), false)
	})
}

// A delete in flight on the leader is not driven again by its reconciler, so
// the client is called once.
func TestHostVolumeLeaderLoss_ReconcilerSkipsInFlightRemoval(t *testing.T) {
	ci.Parallel(t)
	e := newDHVEnv(t, false)
	vol := e.created("data")
	e.reconcile(nil)

	var passes atomic.Int64
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	e.s.dhvCoordinator.setHook(func(point string) {
		switch point {
		case "reconcile-pass":
			passes.Add(1)
		case "delete-marked":
			once.Do(func() {
				close(reached)
				<-release
			})
		}
	})

	done := make(chan error, 1)
	go func() {
		_, err := e.remove(dhvMethodDelete, "", "default", vol.ID, false)
		done <- err
	}()
	select {
	case <-reached:
	case <-time.After(dhvTestWait):
		t.Fatal("the delete did not reach the marked state")
	}
	must.Eq(t, structs.DynamicHostVolumeStateDeleting, e.get("default", vol.ID).State)

	waitPasses(t, &passes, 3)
	e.mustCounts(0, 0)

	close(release)
	select {
	case err := <-done:
		must.NoError(t, err)
	case <-time.After(dhvTestWait):
		t.Fatal("the delete was not answered")
	}
	must.Nil(t, e.get("default", vol.ID))
	e.mustCounts(1, 0)
	waitPasses(t, &passes, 2)
	e.mustCounts(1, 0)
}

// A leader that loses its place after the client call began leaves the volume
// deleting. The next leader, which has an empty in-flight set and its own
// reconciler, drives it to one durable outcome and no further call is made
// once the record is removed.
func TestHostVolumeLeaderLoss_NewLeaderFinishesRemoval(t *testing.T) {
	ci.Parallel(t)
	e := newDHVEnv(t, false)
	vol := e.created("data")

	// The first leader's call does not complete: the reply is lost.
	e.mock.set(func(m *mockClientHostVolume) { m.err = errors.New("synthetic transport failure") })
	_, err := e.remove(dhvMethodDelete, "", "default", vol.ID, false)
	mustCoded(t, err, 502, `client call failed, volume state is "deleting"`)
	must.Eq(t, structs.DynamicHostVolumeStateDeleting, e.get("default", vol.ID).State)
	e.mustCounts(1, 0)

	// The next leader's coordinator starts empty, and its reconciler runs.
	e.s.dhvCoordinator = newDynamicHostVolumeCoordinator()
	e.mock.set(func(m *mockClientHostVolume) { m.err = nil })
	passes := e.reconcile(nil)

	e.waitGone(vol.ID)
	e.mustCounts(2, 0)
	waitPasses(t, passes, 3)
	e.mustCounts(2, 0)

	_, err = e.remove(dhvMethodDelete, "", "default", vol.ID, false)
	mustCoded(t, err, 404, "volume not found")
	e.mustCounts(2, 0)
}

// A snapshot taken while volumes are requested, pending and deleting, and
// restored after those operations finished, brings back the in-flight states,
// and the leader drives each to its outcome again: requested is assigned and
// created, pending becomes ready, deleting is removed.
func TestHostVolumeSnapshotRestore_MidOperationRecovers(t *testing.T) {
	ci.Parallel(t)
	e := newDHVEnv(t, false)
	create := structs.DynamicHostVolumeOriginPluginCreated
	e.seedVolumes(
		dhvSeedVolume("vol-requested", "requested", "", structs.DynamicHostVolumeStateRequested, create),
		dhvSeedVolume("vol-pending", "pending", e.nodeID, structs.DynamicHostVolumeStatePending, create),
		dhvSeedVolume("vol-deleting", "deleting", e.nodeID, structs.DynamicHostVolumeStateDeleting, create),
	)

	snap, err := e.s.fsm.Snapshot()
	must.NoError(t, err)
	saved := bytes.NewBuffer(nil)
	must.NoError(t, snap.Persist(&MockSink{saved, false}))
	snap.Release()

	settled := func() {
		t.Helper()
		for _, id := range []string{"vol-requested", "vol-pending"} {
			got := e.waitState(id, structs.DynamicHostVolumeStateReady)
			must.Eq(t, e.nodeID, got.NodeID)
			must.NotEq(t, "", got.HostPath)
		}
		e.waitGone("vol-deleting")
		must.Len(t, 2, e.records())
	}

	e.reconcile(nil)
	settled()
	e.s.stopDynamicHostVolumeReconciler()

	// Back to the moment of the snapshot.
	must.NoError(t, e.s.fsm.Restore(&MockSink{bytes.NewBuffer(saved.Bytes()), false}))
	must.Eq(t, structs.DynamicHostVolumeStateRequested, e.get("default", "vol-requested").State)
	must.Eq(t, structs.DynamicHostVolumeStatePending, e.get("default", "vol-pending").State)
	must.Eq(t, structs.DynamicHostVolumeStateDeleting, e.get("default", "vol-deleting").State)

	e.reconcile(nil)
	settled()
}

// Concurrent creates and registers of one new name give one volume and one
// client call, and retries that carry the ID of the stored volume change
// nothing and call no client.
//
// It pins placeMu and the name check: without the lock several callers pass
// the check before any record exists. It does not pin the in-flight set, whose
// 409 is allowed but not required, nor the modify-index compare-and-set: an
// identical retry never reaches the update apply, so a mutation of that check
// survives this test.
func TestHostVolumeWrite_ConcurrentRequestsAreIdempotent(t *testing.T) {
	ci.Parallel(t)

	const callers = 8
	type send func(e *dhvEnv, v *structs.DynamicHostVolume) (*structs.DynamicHostVolume, uint64, error)
	race := func(e *dhvEnv, s send, v func() *structs.DynamicHostVolume) (oks []*structs.DynamicHostVolume, errs []error) {
		start := make(chan struct{})
		type result struct {
			vol *structs.DynamicHostVolume
			err error
		}
		results := make(chan result, callers)
		for range callers {
			go func() {
				<-start
				out, _, err := s(e, v())
				results <- result{out, err}
			}()
		}
		close(start)
		for range callers {
			select {
			case r := <-results:
				if r.err != nil {
					errs = append(errs, r.err)
				} else {
					oks = append(oks, r.vol)
				}
			case <-time.After(dhvTestWait):
				e.t.Fatal("a request was not answered in time")
			}
		}
		return oks, errs
	}

	for _, tc := range []struct {
		name  string
		send  send
		fresh func(e *dhvEnv) *structs.DynamicHostVolume
		calls func(e *dhvEnv) int
	}{
		{"create", func(e *dhvEnv, v *structs.DynamicHostVolume) (*structs.DynamicHostVolume, uint64, error) {
			return e.create(v)
		}, func(e *dhvEnv) *structs.DynamicHostVolume { return dhvReqVolume("data") },
			func(e *dhvEnv) int { c, _ := e.mock.counts(); return c }},
		{"register", func(e *dhvEnv, v *structs.DynamicHostVolume) (*structs.DynamicHostVolume, uint64, error) {
			return e.register(v)
		}, func(e *dhvEnv) *structs.DynamicHostVolume { return dhvRegVolume("data", e.nodeID, "/synthetic/data") },
			func(e *dhvEnv) int { _, r := e.mock.counts(); return r }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDHVEnv(t, false)

			// A new name raced by several callers: one record, one client call.
			oks, errs := race(e, tc.send, func() *structs.DynamicHostVolume { return tc.fresh(e) })
			must.Len(t, 1, oks, must.Sprintf("answers: %v", errs))
			must.Len(t, callers-1, errs)
			for _, err := range errs {
				code, msg := codeOf(err)
				must.Eq(t, 400, code, must.Sprintf("answer: %v", err))
				must.Eq(t, hostVolumeErrNameConflict, msg)
			}
			must.Len(t, 1, e.records())
			must.Eq(t, 1, tc.calls(e))
			stored := e.get("default", oks[0].ID)
			must.NotNil(t, stored)
			index, recs := e.snapshotTable()

			// Retries with the stored ID are answered from the record.
			retry := func() *structs.DynamicHostVolume {
				v := tc.fresh(e)
				v.ID = stored.ID
				return v
			}
			oks, errs = race(e, tc.send, retry)
			must.SliceNotEmpty(t, oks, must.Sprintf("answers: %v", errs))
			for _, err := range errs {
				code, msg := codeOf(err)
				must.Eq(t, 409, code, must.Sprintf("answer: %v", err))
				must.True(t, msg == "operation in progress" || strings.HasPrefix(msg, "volume changed"),
					must.Sprintf("answer: %v", err))
			}
			for _, v := range oks {
				must.Eq(t, stored.ID, v.ID)
			}
			e.mustUnchanged(index, recs)
			must.Eq(t, 1, tc.calls(e), must.Sprint(fmt.Sprintf("%s retry called the client", tc.name)))
		})
	}
}

// dhvClaimed is the refusal of a delete or deregistration while a task group
// claim exists for the volume.
const dhvClaimed = "volume has a task group claim; delete the claim first"

// seedClaim stores a sticky claim on the volume that no allocation holds, as a
// stopped job leaves it. It is written below the Raft log like seedAll, so a
// claim delete through Raft can follow.
func (e *dhvEnv) seedClaim(id string, vol *structs.DynamicHostVolume) {
	e.t.Helper()
	e.seed++
	must.Less(e.t, e.s.raft.LastIndex(), e.seed, must.Sprint("too many seeds for the raft index"))
	must.NoError(e.t, e.s.State().UpsertDynamicHostVolumeClaims(e.seed, []*structs.DynamicHostVolumeClaim{dhvUnheldClaim(id, vol)}))
}

func dhvUnheldClaim(id string, vol *structs.DynamicHostVolume) *structs.DynamicHostVolumeClaim {
	return &structs.DynamicHostVolumeClaim{
		ID: id, Namespace: vol.Namespace, JobID: "job-" + id, TaskGroupName: "group",
		VolumeName: vol.Name, VolumeID: vol.ID, AllocationID: uuid.Generate(),
	}
}

func (e *dhvEnv) mustClaim(id string, stored bool) {
	e.t.Helper()
	claim, err := e.s.State().DynamicHostVolumeClaimByID(nil, "default", id)
	must.NoError(e.t, err)
	must.Eq(e.t, stored, claim != nil, must.Sprintf("claim %s stored", id))
}

// Owner decision: a sticky claim blocks the removal of its volume even when no
// live allocation holds it, so a stopped job keeps its volume until the
// operator deletes the claim. Force does not lift it: force only skips the
// client call for a node that is gone. Nothing is written, no client is called,
// and the refusal names neither the job nor the volume's path. Once the claim
// is deleted the same call succeeds.
func TestHostVolumeRemove_UnheldClaimBlocks(t *testing.T) {
	ci.Parallel(t)
	for _, tc := range []struct {
		name     string
		method   string
		origin   structs.DynamicHostVolumeOrigin
		nodeDown bool
		force    bool
		calls    [2]int
	}{
		{"delete", dhvMethodDelete, structs.DynamicHostVolumeOriginPluginCreated, false, false, [2]int{1, 0}},
		{"deregister", dhvMethodDeregister, structs.DynamicHostVolumeOriginRegistered, false, false, [2]int{0, 1}},
		{"delete with force", dhvMethodDelete, structs.DynamicHostVolumeOriginPluginCreated, true, true, [2]int{0, 0}},
		{"deregister with force", dhvMethodDeregister, structs.DynamicHostVolumeOriginRegistered, true, true, [2]int{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDHVEnv(t, false)
			node := e.nodeID
			if tc.nodeDown {
				node = e.stateNode(structs.NodeStatusDown)
			}
			vol := dhvSeedVolume(uuid.Generate(), "data", node, structs.DynamicHostVolumeStateReady, tc.origin)
			e.seedAll(vol)
			e.seedClaim("claim-a", vol)
			before := e.get("default", vol.ID)
			index, recs := e.snapshotTable()

			for range 2 {
				_, err := e.remove(tc.method, "", "default", vol.ID, tc.force)
				mustCoded(t, err, 409, dhvClaimed)
			}
			e.mustUnchanged(index, recs)
			must.Eq(t, before.State, e.get("default", vol.ID).State)
			e.mustClaim("claim-a", true)
			e.mustCounts(0, 0)

			_, err := deleteClaim(rpcClient(t, e.s), "default", "claim-a", e.root)
			must.NoError(t, err)
			e.mustClaim("claim-a", false)

			_, err = e.remove(tc.method, "", "default", vol.ID, tc.force)
			must.NoError(t, err)
			must.Nil(t, e.get("default", vol.ID))
			e.mustCounts(tc.calls[0], tc.calls[1])
		})
	}
}

// A claim written after the check that runs before the first write is still
// seen: the apply of the mark refuses it, so the volume is never marked
// deleting and the client is never called. Raft orders the mark with the plan
// applier, which is the only writer of claims.
func TestHostVolumeRemove_ClaimAfterCheckRefusedAtApply(t *testing.T) {
	ci.Parallel(t)
	for _, tc := range []struct {
		method string
		origin structs.DynamicHostVolumeOrigin
	}{
		{dhvMethodDelete, structs.DynamicHostVolumeOriginPluginCreated},
		{dhvMethodDeregister, structs.DynamicHostVolumeOriginRegistered},
	} {
		t.Run(tc.method, func(t *testing.T) {
			e := newDHVEnv(t, false)
			vol := e.onClient(tc.origin, "default", "data", structs.DynamicHostVolumeStateReady)
			e.seedAll(vol)
			before := e.get("default", vol.ID)

			var once sync.Once
			e.s.dhvCoordinator.setHook(func(point string) {
				if point != "delete-checked" {
					return
				}
				once.Do(func() {
					err := e.s.State().UpsertDynamicHostVolumeClaims(e.s.raft.LastIndex(),
						[]*structs.DynamicHostVolumeClaim{dhvUnheldClaim("claim-late", vol)})
					if err != nil {
						t.Errorf("writing the late claim: %v", err)
					}
				})
			})

			_, err := e.remove(tc.method, "", "default", vol.ID, false)
			mustCoded(t, err, 409, dhvClaimed)
			e.mustKept(before)
			e.mustClaim("claim-late", true)
			e.mustCounts(0, 0)

			e.s.dhvCoordinator.setHook(nil)
			_, err = deleteClaim(rpcClient(t, e.s), "default", "claim-late", e.root)
			must.NoError(t, err)
			_, err = e.remove(tc.method, "", "default", vol.ID, false)
			must.NoError(t, err)
			must.Nil(t, e.get("default", vol.ID))
		})
	}
}

// A volume left deleting with a claim, as a removal started before the owner
// decision leaves it, is not driven by the reconciler while the claim exists:
// the plugin delete would wipe the directory and the removal would then be
// refused. It waits with a fixed code and is removed once the claim is deleted.
func TestHostVolumeReconcile_ClaimedDeletingVolumeWaits(t *testing.T) {
	ci.Parallel(t)
	e := newDHVEnv(t, false)
	vol := dhvSeedVolume("vol-claimed", "claimed", e.nodeID, structs.DynamicHostVolumeStateDeleting,
		structs.DynamicHostVolumeOriginPluginCreated)
	e.seedAll(vol)
	e.seedClaim("claim-a", vol)

	passes := e.reconcile(nil)
	e.waitCode(vol.ID, hostVolumeCodeVolumeClaimed)
	waitPasses(t, passes, 3)
	e.mustCounts(0, 0)
	e.mustClaim("claim-a", true)

	_, err := deleteClaim(rpcClient(t, e.s), "default", "claim-a", e.root)
	must.NoError(t, err)
	e.waitGone(vol.ID)
	e.mustCounts(1, 0)
}
