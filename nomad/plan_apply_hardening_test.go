// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// stickyPlacements puts n placements of the fixture group on node 0 into one
// plan and returns it.
func (f *stickyPlanFixture) stickyPlacements(n int) *structs.Plan {
	allocs := make([]*structs.Allocation, 0, n)
	for i := range n {
		allocs = append(allocs, f.planAlloc(0, i))
	}
	return f.placing(allocs...)
}

// The sticky rule reads the claims and the stored allocations of a group once
// for a node plan, however many placements the plan carries.
func TestPlanApply_StickyViewBuiltOncePerGroup(t *testing.T) {
	ci.Parallel(t)

	f := newStickyPlanFixture(t)
	f.claim(0)
	snap, err := f.state.Snapshot()
	must.NoError(t, err)

	const placements = 5
	plan := f.stickyPlacements(placements)
	cache := &stickyViewCache{}
	fit, reason, err := evaluateDynamicHostVolumesWith(snap, plan, f.nodes[0], nil, cache)
	must.NoError(t, err)
	must.True(t, fit, must.Sprint(reason))
	must.Eq(t, 1, cache.builds, must.Sprint("the sticky view is read once per group"))

	// A second group is a second view.
	other := f.job.Copy()
	other.TaskGroups = append(other.TaskGroups, other.TaskGroups[0].Copy())
	other.TaskGroups[1].Name = "second"
	_, err = cache.get(snap, other, "second")
	must.NoError(t, err)
	must.Eq(t, 2, cache.builds)
}

// Dropping a placement from the live set by its own ID must keep giving the
// answer the uncached rule gave. With one claim held by a live allocation of
// the group on node 0, a placement on node 1 is allowed alongside a second
// placement there, and each is checked without itself.
func TestPlanApply_StickyViewKeepsPerPlacementAnswers(t *testing.T) {
	ci.Parallel(t)

	f := newStickyPlanFixture(t)
	f.claim(0)
	f.store(structs.AllocDesiredStatusRun, structs.AllocClientStatusRunning, f.alloc(0, 0))

	// Both placements share one cached view. Each is checked without itself,
	// and the other is seen as live.
	plan := f.placing(f.planAlloc(1, 1), f.planAlloc(1, 2))
	snap, err := f.state.Snapshot()
	must.NoError(t, err)
	cache := &stickyViewCache{}
	fit, reason, err := evaluateDynamicHostVolumesWith(snap, plan, f.nodes[1], nil, cache)
	must.NoError(t, err)
	must.True(t, fit, must.Sprint(reason))
	must.Eq(t, 1, cache.builds)
}

// A placement is excluded from the live set by its own ID. With claims on both
// volumes and a single placement on node 0, the placement is the only holder
// of the claim on node 0: counting it as live would mark that claim held and
// leave the claim on node 1 free, and the sticky rule would refuse it.
func TestPlanApply_StickyViewExcludesPlacementItself(t *testing.T) {
	ci.Parallel(t)

	f := newStickyPlanFixture(t)
	f.claim(0)
	f.claim(1)

	plan := f.placing(f.planAlloc(0, 0))
	snap, err := f.state.Snapshot()
	must.NoError(t, err)
	fit, reason, err := evaluateDynamicHostVolumesWith(snap, plan, f.nodes[0], nil, &stickyViewCache{})
	must.NoError(t, err)
	must.True(t, fit, must.Sprint(reason))
}

// submitPlansTogether sends the plans through Plan.Submit on real goroutines
// released together, and returns the results in the order of the plans.
func submitPlansTogether(t *testing.T, s *Server, plans ...*structs.Plan) []*structs.PlanResponse {
	t.Helper()
	resps := make([]*structs.PlanResponse, len(plans))
	errs := make([]error, len(plans))
	for _, plan := range plans {
		eval := mock.Eval()
		// The broker hands out one eval per job at a time, so each carries
		// its own job ID. The plan result does not depend on it.
		must.NoError(t, s.State().UpsertEvals(structs.MsgTypeTestSetup, nextDHVIndex(), []*structs.Evaluation{eval}))
		s.evalBroker.Enqueue(eval)
		out, token, err := s.evalBroker.Dequeue([]string{eval.Type}, time.Second)
		must.NoError(t, err)
		must.NotNil(t, out)
		plan.EvalID, plan.EvalToken = out.ID, token
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, plan := range plans {
		wg.Add(1)
		go func(i int, plan *structs.Plan) {
			defer wg.Done()
			<-start
			resp := &structs.PlanResponse{}
			errs[i] = s.RPC("Plan.Submit", &structs.PlanRequest{
				Plan: plan, WriteRequest: structs.WriteRequest{Region: "global"}}, resp)
			resps[i] = resp
		}(i, plan)
	}
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("plans were not answered in time")
	}
	for _, err := range errs {
		must.NoError(t, err)
	}
	return resps
}

func committed(resp *structs.PlanResponse) int {
	n := 0
	for _, allocs := range resp.Result.NodeAllocation {
		n += len(allocs)
	}
	return n
}

// Two plans for the same sticky group that place on the same claimed-to-be
// volume at the same time commit both allocations and one claim.
func TestPlanApply_ConcurrentStickyPlansGiveOneClaim(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	t.Cleanup(cleanup)
	testutil.WaitForLeader(t, s.RPC)

	f := newStickyPlanFixtureOn(t, s.State())
	plans := []*structs.Plan{f.placing(f.planAlloc(0, 0)), f.placing(f.planAlloc(0, 1))}
	for _, p := range plans {
		p.Job = f.job
	}
	resps := submitPlansTogether(t, s, plans...)
	must.Eq(t, 1, committed(resps[0]))
	must.Eq(t, 1, committed(resps[1]))

	iter, err := s.State().DynamicHostVolumeClaimsByJobID(nil, f.job.Namespace, f.job.ID)
	must.NoError(t, err)
	var claims []*structs.DynamicHostVolumeClaim
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		claims = append(claims, raw.(*structs.DynamicHostVolumeClaim))
	}
	must.Len(t, 1, claims, must.Sprint("one claim for the group and volume"))
	must.Eq(t, f.vols[0].ID, claims[0].VolumeID)
}

// Two plans that each place a writer on one single-writer volume, submitted
// together, commit one writer. The other plan is refused and refreshed.
func TestPlanApply_ConcurrentWriterPlansCommitOne(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	t.Cleanup(cleanup)
	testutil.WaitForLeader(t, s.RPC)

	id := uuid.Generate()
	node := mock.Node()
	node.ReservedResources, node.Reserved = nil, nil
	node.HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"data-a": {Name: "data-a", Path: "/synthetic/marker", ID: id},
	}
	vol := &structs.DynamicHostVolume{
		ID: id, Name: "data-a", Namespace: structs.DefaultNamespace, Type: structs.VolumeTypeHost,
		NodeID: node.ID, PluginID: "mkdir", State: structs.DynamicHostVolumeStateReady,
		RequestedCapabilities: []*structs.DynamicHostVolumeCapability{{
			AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
			AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter,
		}},
	}
	job := mock.Job()
	job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{"data": {
		Name: "data", Type: structs.VolumeTypeHost, Source: "data-a",
		AccessMode: structs.CSIVolumeAccessMode(structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter),
	}}
	must.NoError(t, s.State().UpsertNode(structs.MsgTypeTestSetup, 1001, node))
	must.NoError(t, s.State().UpsertDynamicHostVolumes(1002, []*structs.DynamicHostVolume{vol}))
	must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, 1003, nil, job))

	place := func(index int) *structs.Plan {
		a := mock.Alloc()
		a.Job, a.JobID, a.Namespace, a.NodeID = nil, job.ID, job.Namespace, node.ID
		a.TaskGroup = job.TaskGroups[0].Name
		a.Name = structs.AllocName(job.ID, a.TaskGroup, uint(index))
		a.AllocatedResources = &structs.AllocatedResources{
			Tasks: map[string]*structs.AllocatedTaskResources{
				"web": {Cpu: structs.AllocatedCpuResources{CpuShares: 100}, Memory: structs.AllocatedMemoryResources{MemoryMB: 64}},
			},
			Shared: structs.AllocatedSharedResources{DiskMB: 10},
		}
		return &structs.Plan{Job: job, NodeAllocation: map[string][]*structs.Allocation{node.ID: {a}}}
	}
	resps := submitPlansTogether(t, s, place(0), place(1))

	won := committed(resps[0]) + committed(resps[1])
	must.Eq(t, 1, won, must.Sprint("one writer committed"))
	for _, r := range resps {
		if committed(r) == 0 {
			must.NotEq(t, uint64(0), r.Result.RefreshIndex, must.Sprint("the refused plan is refreshed"))
		}
	}
	allocs, err := s.State().AllocsByJob(nil, job.Namespace, job.ID, false)
	must.NoError(t, err)
	must.Len(t, 1, allocs)
}

// BenchmarkPlanApply_StickyClaimView measures the sticky rule for one node plan
// of 8 placements against a job holding 1 to 10000 claims of the group.
func BenchmarkPlanApply_StickyClaimView(b *testing.B) {
	for _, claims := range []int{1, 100, 1000, 10000} {
		b.Run(fmt.Sprintf("claims=%d", claims), func(b *testing.B) {
			store := state.TestStateStore(b)
			index := uint64(1000)
			job := mock.Job()
			job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{"data": {
				Name: "data", Type: structs.VolumeTypeHost, Source: "data-a", Sticky: true,
				AccessMode: structs.CSIVolumeAccessMode(structs.DynamicHostVolumeAccessModeSingleNodeWriter),
			}}
			group := job.TaskGroups[0].Name
			node := mock.Node()
			node.ReservedResources, node.Reserved = nil, nil

			// The first volume is the one the node advertises.
			vols := make([]*structs.DynamicHostVolume, 0, claims)
			cls := make([]*structs.DynamicHostVolumeClaim, 0, claims)
			for i := range claims {
				vid := uuid.Generate()
				// Claims of the group on other volume names are read and then
				// ignored by the rule, as claims left by volumes the job no
				// longer requests are.
				volumeNode, name := uuid.Generate(), fmt.Sprintf("old-%d", i)
				if i == 0 {
					volumeNode, name = node.ID, "data-a"
				}
				vols = append(vols, &structs.DynamicHostVolume{
					ID: vid, Name: name, Namespace: job.Namespace, Type: structs.VolumeTypeHost,
					NodeID: volumeNode, PluginID: "mkdir", State: structs.DynamicHostVolumeStateReady,
					RequestedCapabilities: []*structs.DynamicHostVolumeCapability{{
						AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
						AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeWriter,
					}},
				})
				cls = append(cls, &structs.DynamicHostVolumeClaim{
					ID: uuid.Generate(), Namespace: job.Namespace, JobID: job.ID, TaskGroupName: group,
					VolumeName: name, VolumeID: vid,
				})
			}
			index++
			if err := store.UpsertDynamicHostVolumes(index, vols); err != nil {
				b.Fatal(err)
			}
			index++
			if err := store.UpsertDynamicHostVolumeClaims(index, cls); err != nil {
				b.Fatal(err)
			}
			index++
			if err := store.UpsertJob(structs.MsgTypeTestSetup, index, nil, job); err != nil {
				b.Fatal(err)
			}

			const placements = 8
			plan := &structs.Plan{Job: job, NodeAllocation: map[string][]*structs.Allocation{}}
			for i := range placements {
				a := mock.Alloc()
				a.Job, a.JobID, a.Namespace, a.NodeID = nil, job.ID, job.Namespace, node.ID
				a.TaskGroup = group
				a.Name = structs.AllocName(job.ID, group, uint(i))
				plan.NodeAllocation[node.ID] = append(plan.NodeAllocation[node.ID], a)
			}
			snap, err := store.Snapshot()
			if err != nil {
				b.Fatal(err)
			}
			vol := vols[0]
			node.HostVolumes = map[string]*structs.ClientHostVolumeConfig{
				"data-a": {Name: "data-a", Path: "/synthetic/marker", ID: vol.ID},
			}

			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				fit, reason, err := evaluateDynamicHostVolumes(snap, plan, node, nil)
				if err != nil || !fit {
					b.Fatalf("plan refused: %q %v", reason, err)
				}
			}
		})
	}
}
