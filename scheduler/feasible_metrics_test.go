// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"fmt"
	"testing"
	"time"

	"github.com/armon/go-metrics"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

const hostVolumeFilteredName = "dhvtest.nomad.scheduler.host_volume_filtered"

// captureHostVolumeFiltered replaces the process-wide metrics sink, so the
// tests that use it do not run in parallel. It returns a function that reads
// the counter of one reason and checks the label set of every series.
func captureHostVolumeFiltered(t *testing.T) func(reason string) float64 {
	t.Helper()
	sink := metrics.NewInmemSink(time.Hour, 2*time.Hour)
	cfg := metrics.DefaultConfig("dhvtest")
	cfg.EnableHostname = false
	cfg.EnableRuntimeMetrics = false
	_, err := metrics.NewGlobal(cfg, sink)
	must.NoError(t, err)
	t.Cleanup(func() {
		restore := metrics.DefaultConfig("")
		restore.EnableRuntimeMetrics = false
		_, _ = metrics.NewGlobal(restore, &metrics.BlackholeSink{})
	})
	return func(reason string) float64 {
		var total float64
		for _, iv := range sink.Data() {
			iv.RLock()
			for _, c := range iv.Counters {
				must.Eq(t, hostVolumeFilteredName, c.Name, must.Sprint("unexpected counter"))
				must.Len(t, 1, c.Labels, must.Sprint("the counter has one label"))
				must.Eq(t, "reason", c.Labels[0].Name)
				if c.Labels[0].Value == reason {
					total += float64(c.Count)
				}
			}
			iv.RUnlock()
		}
		return total
	}
}

// Every way the host volume check filters a node has its own fixed code, the
// explanation keeps its template, and neither names a host path or a volume
// ID. The counter counts one per filtering check.
func TestHostVolumeChecker_FilteredMetricCodes(t *testing.T) {
	const hostPath = "/synthetic/host-path-marker"
	fs := structs.DynamicHostVolumeAttachmentModeFilesystem
	ssw := structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter

	cases := []struct {
		name   string
		code   string
		reason string
		setup  func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext)
	}{
		{
			name: "name not advertised", code: "no_volume", reason: FilterConstraintHostVolumes,
			setup: func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext) {
				return basicChecker(t, func(node *structs.Node, vol *structs.DynamicHostVolume) {
					node.HostVolumes["data-b"] = node.HostVolumes["data-a"]
					delete(node.HostVolumes, "data-a")
				})
			},
		},
		{
			name: "static volume mismatch", code: "static_mismatch", reason: FilterConstraintHostVolumes,
			setup: func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext) {
				return basicChecker(t, func(node *structs.Node, vol *structs.DynamicHostVolume) {
					node.HostVolumes["data-a"].ID = ""
					node.HostVolumes["data-a"].ReadOnly = true
				})
			},
		},
		{
			name: "record in another namespace", code: "volume_missing",
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeMissingTemplate, "data-a"),
			setup: func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext) {
				return basicChecker(t, func(node *structs.Node, vol *structs.DynamicHostVolume) { vol.Namespace = "ns-b" })
			},
		},
		{
			name: "record pending", code: "volume_not_ready",
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeNotReadyTemplate, "data-a"),
			setup: func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext) {
				return basicChecker(t, func(node *structs.Node, vol *structs.DynamicHostVolume) {
					vol.State = structs.DynamicHostVolumeStatePending
				})
			},
		},
		{
			name: "capability mismatch", code: "no_capability",
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"),
			setup: func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext) {
				return basicChecker(t, func(node *structs.Node, vol *structs.DynamicHostVolume) {
					vol.RequestedCapabilities = []*structs.DynamicHostVolumeCapability{{
						AttachmentMode: fs, AccessMode: structs.DynamicHostVolumeAccessModeSingleNodeReader}}
				})
			},
		},
		{
			name: "writer already in the plan", code: "writer_conflict",
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeWriterTemplate, "data-a"),
			setup: func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext) {
				checker, node, ctx := basicChecker(t, func(node *structs.Node, vol *structs.DynamicHostVolume) {
					vol.RequestedCapabilities = []*structs.DynamicHostVolumeCapability{{AttachmentMode: fs, AccessMode: ssw}}
				})
				placing := dynamicWriterAlloc(node, "ns-a", "data-a", ssw, false)
				ctx.Plan().Job = placing.Job
				ctx.Plan().AppendAlloc(dynamicWriterAlloc(node, "ns-a", "data-a", ssw, false), nil)
				checker.SetVolumes("example.group[0]", placing.Job.TaskGroups[0].Volumes)
				return checker, node, ctx
			},
		},
		{
			name: "allocations cannot be read", code: "state_error",
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeWriterTemplate, "data-a"),
			setup: func(t *testing.T) (*HostVolumeChecker, *structs.Node, *EvalContext) {
				_, node, ctx := basicChecker(t, func(node *structs.Node, vol *structs.DynamicHostVolume) {
					vol.RequestedCapabilities = []*structs.DynamicHostVolumeCapability{{AttachmentMode: fs, AccessMode: ssw}}
				})
				checker := NewHostVolumeChecker(&allocsByNodeFailingContext{Context: ctx})
				checker.SetNamespace("ns-a")
				checker.SetVolumes("example.group[0]", map[string]*structs.VolumeRequest{"data": {
					Type: "host", Source: "data-a", AccessMode: structs.CSIVolumeAccessMode(ssw)}})
				return checker, node, ctx
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			read := captureHostVolumeFiltered(t)
			checker, node, ctx := tc.setup(t)
			must.False(t, checker.Feasible(node))
			must.Eq(t, 1, read(tc.code))

			filtered := ctx.Metrics().ConstraintFiltered
			must.MapLen(t, 1, filtered)
			must.MapContainsKey(t, filtered, tc.reason)
			for reason := range filtered {
				must.StrNotContains(t, reason, hostPath)
			}

			// Every filtering check counts, so a second check counts again.
			must.False(t, checker.Feasible(node))
			must.Eq(t, 2, read(tc.code))
		})
	}

	t.Run("sticky claim", func(t *testing.T) {
		read := captureHostVolumeFiltered(t)
		f := newStickyFixture(t)
		f.claim(0)
		must.Eq(t, [2]bool{true, false}, f.feasible())
		must.Eq(t, 1, read("sticky"))
		must.MapContainsKey(t, f.ctx.Metrics().ConstraintFiltered, FilterConstraintHostVolumes)
	})

	t.Run("a feasible node is not counted", func(t *testing.T) {
		read := captureHostVolumeFiltered(t)
		checker, node, _ := basicChecker(t, nil)
		must.True(t, checker.Feasible(node))
		for _, code := range []string{"no_volume", "static_mismatch", "volume_missing", "volume_not_ready",
			"no_capability", "writer_conflict", "sticky", "state_error"} {
			must.Eq(t, 0, read(code))
		}
	})
}

// basicChecker is a checker for a node with one ready dynamic volume named
// data-a in namespace ns-a, after the mutation.
func basicChecker(t *testing.T, mutate func(*structs.Node, *structs.DynamicHostVolume)) (*HostVolumeChecker, *structs.Node, *EvalContext) {
	t.Helper()
	store, ctx := testContext(t)
	upsertTestNamespaces(t, store, "ns-a", "ns-b")
	id := uuid.Generate()
	node := dynamicHostVolumeNode(id, "data-a", "/synthetic/host-path-marker")
	vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a")
	if mutate != nil {
		mutate(node, vol)
	}
	must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1001, node))
	checker := NewHostVolumeChecker(ctx)
	checker.SetNamespace("ns-a")
	checker.SetVolumes("example.group[0]", map[string]*structs.VolumeRequest{"data": {
		Type: "host", Source: "data-a", ReadOnly: false}})
	return checker, node, ctx
}
