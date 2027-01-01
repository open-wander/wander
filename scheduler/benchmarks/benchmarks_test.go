// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package benchmarks

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-version"
	"github.com/stretchr/testify/require"

	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/scheduler"
)

// BenchmarkSchedulerExample is an example of how to write a one-off
// benchmark for the Nomad scheduler. The starting state for your
// implementation will depend on the following environment variables:
//
//   - NOMAD_BENCHMARK_DATADIR: path to data directory
//   - NOMAD_BENCHMARK_SNAPSHOT: path to raft snapshot
//   - neither: empty starting state
//
// You can run a profile for this benchmark with the usual -cpuprofile
// -memprofile flags.
func BenchmarkSchedulerExample(b *testing.B) {

	h := NewBenchmarkingHarness(b)
	var eval *structs.Evaluation

	// (implement me!) this is your setup for the state and the eval
	// you're going to process, all of which happens before benchmarking
	// starts. If you're benchmarking a real world datadir or snapshot,
	// you should assert your assumptions about the contents here.
	{
		upsertNodes(h, 5000, 100)

		iter, err := h.State.Nodes(nil)
		require.NoError(b, err)
		nodes := 0
		for {
			raw := iter.Next()
			if raw == nil {
				break
			}
			nodes++
		}
		require.Equal(b, 5000, nodes)
		job := generateJob(true, 600)
		eval = upsertJob(h, job)
	}

	// (implement me!) Note that h.Process doesn't return errors for
	// most states that result in blocked plans, so it's recommended
	// you write an assertion section here so that you're sure you're
	// benchmarking a successful run and not a failed plan.
	{
		err := h.Process(scheduler.NewServiceScheduler, eval)
		require.NoError(b, err)
		require.Len(b, h.Plans, 1)
		require.False(b, h.Plans[0].IsNoOp())
	}

	for i := 0; i < b.N; i++ {
		err := h.Process(scheduler.NewServiceScheduler, eval)
		require.NoError(b, err)
	}
}

// BenchmarkServiceScheduler exercises the service scheduler at a
// variety of cluster sizes, with both spread and non-spread jobs
func BenchmarkServiceScheduler(b *testing.B) {

	clusterSizes := []int{1000, 5000, 10000}
	rackSets := []int{10, 25, 50, 75}
	jobSizes := []int{300, 600, 900, 1200}

	type benchmark struct {
		name        string
		clusterSize int
		racks       int
		jobSize     int
		withSpread  bool
	}

	benchmarks := []benchmark{}
	for _, clusterSize := range clusterSizes {
		for _, racks := range rackSets {
			for _, jobSize := range jobSizes {
				benchmarks = append(benchmarks,
					benchmark{
						name: fmt.Sprintf("%d nodes %d racks %d allocs spread",
							clusterSize, racks, jobSize,
						),
						clusterSize: clusterSize, racks: racks, jobSize: jobSize,
						withSpread: true,
					},
				)
				benchmarks = append(benchmarks,
					benchmark{
						name: fmt.Sprintf("%d nodes %d racks %d allocs no spread",
							clusterSize, racks, jobSize,
						),
						clusterSize: clusterSize, racks: racks, jobSize: jobSize,
						withSpread: false,
					},
				)
			}
		}
	}

	for _, bm := range benchmarks {
		b.Run(bm.name, func(b *testing.B) {
			h := scheduler.NewHarness(b)
			upsertNodes(h, bm.clusterSize, bm.racks)
			job := generateJob(bm.withSpread, bm.jobSize)
			eval := upsertJob(h, job)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				err := h.Process(scheduler.NewServiceScheduler, eval)
				require.NoError(b, err)
			}
		})
	}
}

// BenchmarkSystemScheduler exercises the system scheduler at a variety of
// cluster sizes. Plans are accepted without being written to state, so every
// iteration repeats the same work from the same starting state.
func BenchmarkSystemScheduler(b *testing.B) {

	clusterSizes := []int{1000, 5000, 10000}
	const racks = 64

	scenarios := []struct {
		name string

		// constrained limits the job to the nodes in one rack.
		constrained bool

		// placed writes the job's allocations to state before timing starts.
		placed bool

		// destructive changes the job after placement, so that every
		// allocation is replaced.
		destructive bool
	}{
		{name: "place"},
		{name: "place on 1 node in 64", constrained: true},
		{name: "no change", placed: true},
		{name: "destructive update", placed: true, destructive: true},
	}

	for _, clusterSize := range clusterSizes {
		for _, sc := range scenarios {
			b.Run(fmt.Sprintf("%d nodes %s", clusterSize, sc.name), func(b *testing.B) {
				h := scheduler.NewHarness(b)
				upsertNodes(h, clusterSize, racks)
				job := generateSystemJob(sc.constrained)
				eval := upsertJob(h, job)
				if sc.placed {
					require.NoError(b, h.Process(scheduler.NewSystemScheduler, eval))
				}
				if sc.destructive {
					job = job.Copy()
					job.TaskGroups[0].Tasks[0].Config["command"] = "/bin/true"
					eval = upsertJob(h, job)
				}

				want := clusterSize
				switch {
				case sc.constrained:
					want = (clusterSize + racks - 1) / racks
				case sc.placed && !sc.destructive:
					want = 0
				}

				logger := hclog.NewNullLogger()
				snap := h.Snapshot()
				planner := &discardPlanner{}
				process := func() {
					sched := scheduler.NewSystemScheduler(logger, nil, snap, planner)
					require.NoError(b, sched.Process(eval))
				}

				// A scenario that places the wrong number of allocations
				// would time some other path through the scheduler.
				process()
				require.Equal(b, want, planner.placements)

				for b.Loop() {
					process()
				}
			})
		}
	}
}

func generateSystemJob(constrained bool) *structs.Job {
	job := mock.SystemJob()
	job.Datacenters = []string{"dc-1", "dc-2"}
	job.Constraints = []*structs.Constraint{}
	if constrained {
		job.Constraints = []*structs.Constraint{{
			LTarget: "${meta.rack}",
			RTarget: "r0",
			Operand: "=",
		}}
	}
	job.TaskGroups[0].Tasks[0].Resources.Networks = nil
	return job
}

// discardPlanner accepts every plan in full without writing it to state, so a
// benchmark can process the same evaluation repeatedly from the same starting
// state.
type discardPlanner struct {
	// placements counts the allocations the last plan placed.
	placements int
}

func (p *discardPlanner) SubmitPlan(plan *structs.Plan) (*structs.PlanResult, scheduler.State, error) {
	p.placements = 0
	for _, allocs := range plan.NodeAllocation {
		p.placements += len(allocs)
	}
	return &structs.PlanResult{
		NodeUpdate:        plan.NodeUpdate,
		NodeAllocation:    plan.NodeAllocation,
		NodePreemptions:   plan.NodePreemptions,
		Deployment:        plan.Deployment,
		DeploymentUpdates: plan.DeploymentUpdates,
	}, nil, nil
}

func (p *discardPlanner) UpdateEval(*structs.Evaluation) error  { return nil }
func (p *discardPlanner) CreateEval(*structs.Evaluation) error  { return nil }
func (p *discardPlanner) ReblockEval(*structs.Evaluation) error { return nil }

func (p *discardPlanner) ServersMeetMinimumVersion(*version.Version, bool) bool { return true }

func (p *discardPlanner) ServersMeetMinimumWanderVersion(*version.Version) bool { return true }

func upsertJob(h *scheduler.Harness, job *structs.Job) *structs.Evaluation {
	err := h.State.UpsertJob(structs.MsgTypeTestSetup, h.NextIndex(), nil, job)
	if err != nil {
		panic(err)
	}
	eval := &structs.Evaluation{
		Namespace:   structs.DefaultNamespace,
		ID:          uuid.Generate(),
		Priority:    job.Priority,
		TriggeredBy: structs.EvalTriggerJobRegister,
		JobID:       job.ID,
		Status:      structs.EvalStatusPending,
	}
	err = h.State.UpsertEvals(structs.MsgTypeTestSetup,
		h.NextIndex(), []*structs.Evaluation{eval})
	if err != nil {
		panic(err)
	}
	return eval
}

func generateJob(withSpread bool, jobSize int) *structs.Job {
	job := mock.Job()
	job.Datacenters = []string{"dc-1", "dc-2"}
	if withSpread {
		job.Spreads = []*structs.Spread{{Attribute: "${meta.rack}"}}
	}
	job.Constraints = []*structs.Constraint{}
	job.TaskGroups[0].Count = jobSize
	job.TaskGroups[0].Networks = nil
	job.TaskGroups[0].Services = []*structs.Service{}
	job.TaskGroups[0].Tasks[0].Resources = &structs.Resources{
		CPU:      6000,
		MemoryMB: 6000,
	}
	return job
}

func upsertNodes(h *scheduler.Harness, count, racks int) {

	datacenters := []string{"dc-1", "dc-2"}

	for i := range count {
		node := mock.Node()
		node.Datacenter = datacenters[i%2]
		node.Meta = map[string]string{}
		node.Meta["rack"] = fmt.Sprintf("r%d", i%racks)
		cpuShares := 14000
		memoryMB := 32000
		diskMB := 100 * 1024

		node.NodeResources = &structs.NodeResources{
			Cpu: structs.NodeCpuResources{
				CpuShares: int64(cpuShares),
			},
			Memory: structs.NodeMemoryResources{
				MemoryMB: int64(memoryMB),
			},
			Disk: structs.NodeDiskResources{
				DiskMB: int64(diskMB),
			},
			Networks: []*structs.NetworkResource{
				{
					Mode:   "host",
					Device: "eth0",
					CIDR:   "192.168.0.100/32",
					MBits:  1000,
				},
			},
		}

		// The class must include the rack, or the scheduler's class cache
		// treats every node as the first one it checks.
		if err := node.ComputeClass(); err != nil {
			panic(err)
		}

		err := h.State.UpsertNode(structs.MsgTypeTestSetup, h.NextIndex(), node)
		if err != nil {
			panic(err)
		}
	}
}
