// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/armon/go-metrics"
	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// The tests in this file replace the process-wide metrics sink, so none of
// them runs in parallel. They compare label sets and counts the test itself
// caused, because a server of another test may write to the same sink.

const hvmService = "dhvtest"

// hostVolumeMetricLabelNames is the label set of every new server metric. A
// series with another label, or a metric not in the table, fails the test.
var hostVolumeMetricLabelNames = map[string][]string{
	"nomad.host_volume.operation":     {"operation", "outcome"},
	"nomad.host_volume.volumes":       {"namespace", "state"},
	"nomad.host_volume.claims":        {"namespace"},
	"nomad.host_volume.reconcile":     {"outcome"},
	"nomad.host_volume.plan_rejected": {"reason"},
}

type hvmSeries struct {
	name   string
	labels map[string]string
	value  float64
}

func (s hvmSeries) key() string {
	var parts []string
	for k, v := range s.labels {
		parts = append(parts, k+"="+v)
	}
	slices.Sort(parts)
	return s.name + "{" + strings.Join(parts, ",") + "}"
}

func captureHostVolumeMetrics(t *testing.T) *metrics.InmemSink {
	t.Helper()
	sink := metrics.NewInmemSink(time.Hour, 2*time.Hour)
	cfg := metrics.DefaultConfig(hvmService)
	cfg.EnableHostname = false
	cfg.EnableRuntimeMetrics = false
	_, err := metrics.NewGlobal(cfg, sink)
	must.NoError(t, err)
	t.Cleanup(func() {
		restore := metrics.DefaultConfig("")
		restore.EnableRuntimeMetrics = false
		_, _ = metrics.NewGlobal(restore, &metrics.BlackholeSink{})
	})
	return sink
}

// hostVolumeSeries returns the counters (summed over intervals) and the gauges
// (last value) of the new metrics, and fails on a label that is not in the
// table.
func hostVolumeSeries(t *testing.T, sink *metrics.InmemSink) (counters, gauges map[string]hvmSeries) {
	t.Helper()
	counters, gauges = map[string]hvmSeries{}, map[string]hvmSeries{}
	check := func(name string, labels []metrics.Label) (hvmSeries, bool) {
		name = strings.TrimPrefix(name, hvmService+".")
		allowed, ok := hostVolumeMetricLabelNames[name]
		if !ok {
			return hvmSeries{}, false
		}
		s := hvmSeries{name: name, labels: map[string]string{}}
		for _, l := range labels {
			must.SliceContains(t, allowed, l.Name, must.Sprintf("metric %s has label %s", name, l.Name))
			s.labels[l.Name] = l.Value
		}
		must.Len(t, len(allowed), labels, must.Sprintf("metric %s must carry exactly %v", name, allowed))
		return s, true
	}
	for _, iv := range sink.Data() {
		iv.RLock()
		for _, c := range iv.Counters {
			if s, ok := check(c.Name, c.Labels); ok {
				prev := counters[s.key()]
				s.value = prev.value + float64(c.Count)
				counters[s.key()] = s
			}
		}
		for _, g := range iv.Gauges {
			if s, ok := check(g.Name, g.Labels); ok {
				s.value = float64(g.Value)
				gauges[s.key()] = s
			}
		}
		iv.RUnlock()
	}
	return counters, gauges
}

func counterValue(counters map[string]hvmSeries, name string, labels map[string]string) float64 {
	return counters[hvmSeries{name: name, labels: labels}.key()].value
}

// mustNoForbiddenLabelValue fails when a label value is one of the strings a
// label must never carry.
func mustNoForbiddenLabelValue(t *testing.T, all map[string]hvmSeries, forbidden ...string) {
	t.Helper()
	for _, s := range all {
		for k, v := range s.labels {
			for _, f := range forbidden {
				must.StrNotContains(t, v, f, must.Sprintf("%s label %s", s.name, k))
			}
		}
	}
}

// Each operation counted matches one audit line: the counter and the line are
// written from the same outcome, for allowed, denied and failed calls alike.
func TestHostVolumeMetrics_OperationCounterMatchesAudit(t *testing.T) {
	sink := captureHostVolumeMetrics(t)
	a := newAuditEnv(t, true)
	e := a.dhvEnv
	const bogus = "00000000-0000-0000-0000-000000000000"

	_, _, err := e.create(dhvReqVolume("m1"))
	must.NoError(t, err)
	_, _, err = e.call("HostVolume.Create", bogus, "default", dhvReqVolume("m2"))
	must.Error(t, err)
	_, _, err = e.create(dhvReqVolume(""))
	must.Error(t, err)
	_, err = e.remove(dhvMethodDelete, "", "default", "missing", false)
	must.Error(t, err)
	_, err = e.remove(dhvMethodDeregister, "", "default", "missing", true)
	must.Error(t, err)
	_, err = deleteClaim(rpcClient(t, e.s), "default", "missing", e.root)
	must.Error(t, err)

	want := map[string]float64{}
	for _, l := range auditLines(t, a.logs) {
		want[fmt.Sprintf("%v/%v", l["operation"], l["outcome"])]++
	}
	must.MapLen(t, 6, want)

	counters, _ := hostVolumeSeries(t, sink)
	got := map[string]float64{}
	for _, s := range counters {
		if s.name == "nomad.host_volume.operation" {
			got[s.labels["operation"]+"/"+s.labels["outcome"]] = s.value
		}
	}
	must.Eq(t, want, got)
	mustNoForbiddenLabelValue(t, counters, "m1", "missing", e.nodeID, a.accessor, e.root, "synthetic")
}

// A call a follower forwards counts once, on the server that applies it, as
// its audit line does.
func TestHostVolumeMetrics_ForwardedCallCountsOnce(t *testing.T) {
	sink := captureHostVolumeMetrics(t)
	logs1, logs2 := &lockedBuffer{}, &lockedBuffer{}
	s1, cleanup1 := TestServer(t, auditLogger(logs1))
	defer cleanup1()
	s2, cleanup2 := TestServer(t, func(c *Config) {
		auditLogger(logs2)(c)
		c.BootstrapExpect = 0
	})
	defer cleanup2()
	TestJoin(t, s1, s2)
	testutil.WaitForLeader(t, s1.RPC)
	testutil.WaitForResult(func() (bool, error) {
		return len(s1.serf.Members()) == 2 && len(s1.raft.GetConfiguration().Configuration().Servers) == 2, errors.New("not joined")
	}, func(err error) { must.NoError(t, err) })
	follower := s2
	if s2.IsLeader() {
		follower = s1
	}

	var resp structs.HostVolumeDeleteResponse
	err := msgpackrpc.CallWithCodec(rpcClient(t, follower), "HostVolume.Delete", &structs.HostVolumeDeleteRequest{
		VolumeID: "missing", WriteRequest: structs.WriteRequest{Region: "global", Namespace: "default"}}, &resp)
	must.Error(t, err)

	counters, _ := hostVolumeSeries(t, sink)
	must.Eq(t, 1, counterValue(counters, "nomad.host_volume.operation",
		map[string]string{"operation": "delete", "outcome": "not_found"}))
}

// The reconciler counts what it settles with the outcome of the audit line,
// and an attempt that settles nothing as a retry.
func TestHostVolumeMetrics_ReconcileOutcomes(t *testing.T) {
	sink := captureHostVolumeMetrics(t)
	a := newAuditEnv(t, false)
	e := a.dhvEnv
	vol := dhvSeedVolume("vol-1", "data", e.nodeID, structs.DynamicHostVolumeStatePending, structs.DynamicHostVolumeOriginPluginCreated)
	vol.ModifyTime = time.Now().UnixNano()
	e.seedVolumes(vol)
	e.mock.set(func(m *mockClientHostVolume) { m.err = errors.New("synthetic transport failure") })
	passes := e.reconcile(nil)
	waitPasses(t, passes, 6)

	counters, _ := hostVolumeSeries(t, sink)
	must.Positive(t, counterValue(counters, "nomad.host_volume.reconcile", map[string]string{"outcome": "retry"}))
	must.Eq(t, 0, counterValue(counters, "nomad.host_volume.reconcile", map[string]string{"outcome": "ready"}))

	e.mock.set(func(m *mockClientHostVolume) { m.err = nil })
	e.waitState("vol-1", structs.DynamicHostVolumeStateReady)
	waitPasses(t, passes, 6)
	counters, _ = hostVolumeSeries(t, sink)
	must.Eq(t, 1, counterValue(counters, "nomad.host_volume.reconcile", map[string]string{"outcome": "ready"}))
	mustNoForbiddenLabelValue(t, counters, "vol-1", "data", e.nodeID, "synthetic")
}

func TestHostVolumeMetrics_ReconcileOutcomeIsClosed(t *testing.T) {
	sink := captureHostVolumeMetrics(t)
	countHostVolumeReconcile("/synthetic/path text")
	counters, _ := hostVolumeSeries(t, sink)
	must.Eq(t, 1, counterValue(counters, "nomad.host_volume.reconcile", map[string]string{"outcome": "other"}))
	// Only reconcile series are compared: a server goroutine of an earlier test
	// in the package may still write other metrics to the global sink.
	var reconcile []hvmSeries
	for _, s := range counters {
		if s.name == "nomad.host_volume.reconcile" {
			reconcile = append(reconcile, s)
		}
	}
	must.Len(t, 1, reconcile)
}

// stored returns a copy of the stored record of volume i, with its indexes, so
// that a write of it passes the compare-and-set.
func (f *stickyPlanFixture) stored(i int) *structs.DynamicHostVolume {
	vol, err := f.state.DynamicHostVolumeByID(nil, f.vols[i].Namespace, f.vols[i].ID)
	must.NoError(f.t, err)
	must.NotNil(f.t, vol)
	return vol.Copy()
}

// A plan refused for a host volume is counted by the code of the reason, never
// by its prose, and a plan that fits is not counted.
func TestHostVolumeMetrics_PlanRejectionCodes(t *testing.T) {
	sink := captureHostVolumeMetrics(t)

	// unusable: the record is no longer ready.
	f := newStickyPlanFixture(t)
	pending := f.stored(0)
	pending.State = structs.DynamicHostVolumeStatePending
	f.write(func(i uint64) error {
		return f.state.UpsertDynamicHostVolumes(i, []*structs.DynamicHostVolume{pending})
	})
	fit, reason := f.evaluate(f.placing(f.planAlloc(0, 0)), 0)
	must.False(t, fit)
	must.Eq(t, planRejectDynamicHostVolumeUnusable, reason)

	// sticky: the group holds a free claim on the other volume.
	f = newStickyPlanFixture(t)
	f.claim(0)
	fit, reason = f.evaluate(f.placing(f.planAlloc(1, 0)), 1)
	must.False(t, fit)
	must.Eq(t, planRejectDynamicHostVolumeSticky, reason)

	// writer: two placements of a single-writer volume in one plan.
	f = newStickyPlanFixture(t)
	ssw := structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter
	single := f.stored(0)
	single.RequestedCapabilities = []*structs.DynamicHostVolumeCapability{{
		AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem, AccessMode: ssw}}
	f.write(func(i uint64) error { return f.state.UpsertDynamicHostVolumes(i, []*structs.DynamicHostVolume{single}) })
	f.job.TaskGroups[0].Volumes["data"].AccessMode = structs.CSIVolumeAccessMode(ssw)
	f.job.TaskGroups[0].Volumes["data"].Sticky = false
	f.write(func(i uint64) error { return f.state.UpsertJob(structs.MsgTypeTestSetup, i, nil, f.job) })
	fit, reason = f.evaluate(f.placing(f.planAlloc(0, 0), f.planAlloc(0, 1)), 0)
	must.False(t, fit)
	must.Eq(t, planRejectDynamicHostVolumeWriter, reason)

	// A plan that fits counts nothing.
	f = newStickyPlanFixture(t)
	fit, _ = f.evaluate(f.placing(f.planAlloc(0, 0)), 0)
	must.True(t, fit)

	counters, _ := hostVolumeSeries(t, sink)
	got := map[string]float64{}
	// Only plan rejection series are compared: a server goroutine of an
	// earlier test in the package may still write other metrics to the sink.
	for _, s := range counters {
		if s.name == "nomad.host_volume.plan_rejected" {
			got[s.labels["reason"]] = s.value
		}
	}
	must.Eq(t, map[string]float64{"unusable": 1, "sticky": 1, "writer": 1}, got)
	mustNoForbiddenLabelValue(t, counters, "dynamic host volume", "synthetic", "host-path")
}

// The leader publishes a gauge for every state of every namespace that holds a
// volume or a claim, with 0 when none is in it, and keeps a namespace that has
// emptied at 0.
func TestHostVolumeMetrics_LeaderGauges(t *testing.T) {
	sink := captureHostVolumeMetrics(t)
	s, cleanup := TestServer(t, func(c *Config) { c.StatsCollectionInterval = 20 * time.Millisecond })
	t.Cleanup(cleanup)
	testutil.WaitForLeader(t, s.RPC)
	must.NoError(t, s.State().UpsertNamespaces(50, []*structs.Namespace{{Name: "metrics-ns"}}))

	mk := func(id, ns string, st structs.DynamicHostVolumeState) *structs.DynamicHostVolume {
		v := dhvSeedVolume(id, "n-"+id, "node-synthetic", st, structs.DynamicHostVolumeOriginPluginCreated)
		v.Namespace = ns
		return v
	}
	must.NoError(t, s.State().UpsertDynamicHostVolumes(51, []*structs.DynamicHostVolume{
		mk("g1", "default", structs.DynamicHostVolumeStateReady), mk("g2", "default", structs.DynamicHostVolumeStateReady),
		mk("g3", "default", structs.DynamicHostVolumeStatePending), mk("g4", "default", structs.DynamicHostVolumeState("odd")),
		mk("g5", "metrics-ns", structs.DynamicHostVolumeStateFailed),
	}))
	must.NoError(t, s.State().UpsertDynamicHostVolumeClaims(52, []*structs.DynamicHostVolumeClaim{
		{ID: "claim-1", Namespace: "metrics-ns", JobID: "job-synthetic", TaskGroupName: "g", VolumeName: "n-g5", VolumeID: "g5", AllocationID: "a", AllocationIndex: 1},
		{ID: "claim-2", Namespace: "metrics-ns", JobID: "job-synthetic", TaskGroupName: "h", VolumeName: "n-g5", VolumeID: "g5", AllocationID: "b", AllocationIndex: 1},
	}))

	vol := func(ns, st string) map[string]string { return map[string]string{"namespace": ns, "state": st} }
	waitGauge := func(name string, labels map[string]string, want float64) {
		t.Helper()
		testutil.WaitForResult(func() (bool, error) {
			_, gauges := hostVolumeSeries(t, sink)
			g, ok := gauges[hvmSeries{name: name, labels: labels}.key()]
			return ok && g.value == want, fmt.Errorf("gauge %s %v is %v, want %v", name, labels, g.value, want)
		}, func(err error) { must.NoError(t, err) })
	}
	waitGauge("nomad.host_volume.volumes", vol("default", "ready"), 2)
	waitGauge("nomad.host_volume.volumes", vol("default", "pending"), 1)
	waitGauge("nomad.host_volume.volumes", vol("default", "other"), 1)
	waitGauge("nomad.host_volume.volumes", vol("default", "failed"), 0)
	waitGauge("nomad.host_volume.volumes", vol("metrics-ns", "failed"), 1)
	waitGauge("nomad.host_volume.claims", map[string]string{"namespace": "metrics-ns"}, 2)
	waitGauge("nomad.host_volume.claims", map[string]string{"namespace": "default"}, 0)

	// The loop stops with its channel.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func(stopCh chan struct{}) {
		defer close(done)
		s.publishHostVolumeMetrics(stopCh)
	}(stop)
	close(stop)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the gauge loop did not stop")
	}

	// A namespace whose volumes and claims are gone keeps reporting 0.
	var claimDeletes []state.DynamicHostVolumeClaimDelete
	for _, id := range []string{"claim-1", "claim-2"} {
		claim, err := s.State().DynamicHostVolumeClaimByID(nil, "metrics-ns", id)
		must.NoError(t, err)
		claimDeletes = append(claimDeletes, state.DynamicHostVolumeClaimDelete{
			Namespace: "metrics-ns", ID: id, ExpectedModifyIndex: claim.ModifyIndex})
	}
	must.NoError(t, s.State().DeleteDynamicHostVolumeClaims(60, claimDeletes))
	gone, err := s.State().DynamicHostVolumeByID(nil, "metrics-ns", "g5")
	must.NoError(t, err)
	must.NoError(t, s.State().DeleteDynamicHostVolumes(61, []state.DynamicHostVolumeDelete{{
		Namespace: "metrics-ns", ID: "g5", ExpectedModifyIndex: gone.ModifyIndex}}))
	waitGauge("nomad.host_volume.volumes", vol("metrics-ns", "failed"), 0)
	waitGauge("nomad.host_volume.claims", map[string]string{"namespace": "metrics-ns"}, 0)

	_, gauges := hostVolumeSeries(t, sink)
	mustNoForbiddenLabelValue(t, gauges, "g1", "g5", "claim-", "job-synthetic", "node-synthetic", "n-g")
}

// A server that is not the leader publishes nothing, although its state holds
// the same volumes.
func TestHostVolumeMetrics_FollowerPublishesNoGauges(t *testing.T) {
	sink := captureHostVolumeMetrics(t)
	s, cleanup := TestServer(t, func(c *Config) { c.BootstrapExpect = 3 })
	t.Cleanup(cleanup)
	must.False(t, s.IsLeader())
	must.NoError(t, s.State().UpsertDynamicHostVolumes(51, []*structs.DynamicHostVolume{
		dhvSeedVolume("f1", "n-f1", "node-synthetic", structs.DynamicHostVolumeStateReady, structs.DynamicHostVolumeOriginPluginCreated)}))

	seen := map[string]struct{}{}
	s.publishHostVolumeGauges(seen)
	must.MapLen(t, 0, seen)
	_, gauges := hostVolumeSeries(t, sink)
	must.MapLen(t, 0, gauges)
}

// The reason codes of a plan rejection are short codes that never repeat the
// prose of the plan applier.
func TestHostVolumeMetrics_PlanRejectCodesAreShort(t *testing.T) {
	must.Eq(t, map[string]string{
		planRejectDynamicHostVolumeUnusable: "unusable",
		planRejectDynamicHostVolumeWriter:   "writer",
		planRejectDynamicHostVolumeSticky:   "sticky",
	}, hostVolumePlanRejectCodes)
	sink := captureHostVolumeMetrics(t)
	countHostVolumePlanRejection("node is not ready for placements")
	counters, _ := hostVolumeSeries(t, sink)
	must.MapLen(t, 0, counters)
}
