// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"time"

	"github.com/armon/go-metrics"

	"github.com/open-wander/wander/nomad/structs"
)

// Metrics of dynamic host volumes on the server. Every label value comes from
// a closed set in this file or, for the namespace of a gauge, from a record in
// the state store. No label is ever a volume name or ID, a host path, a plugin
// parameter, a job ID, a node ID or error text, because each of those is
// unbounded or sensitive. The reference table is in
// docs/compatibility/dynamic-host-volumes-provenance.md.
var (
	// hostVolumeMetricOperation counts the operations of the audit trail, by
	// operation and outcome. It is written by the same helper as the audit line,
	// from the same outcome value.
	hostVolumeMetricOperation = []string{"nomad", "host_volume", "operation"}

	// hostVolumeMetricVolumes and hostVolumeMetricClaims are gauges the leader
	// publishes: the volumes by namespace and state, and the sticky claims by
	// namespace.
	hostVolumeMetricVolumes = []string{"nomad", "host_volume", "volumes"}
	hostVolumeMetricClaims  = []string{"nomad", "host_volume", "claims"}

	// hostVolumeMetricReconcile counts what the leader's reconciler did.
	hostVolumeMetricReconcile = []string{"nomad", "host_volume", "reconcile"}

	// hostVolumeMetricPlanRejected counts the node plans the plan applier
	// refused because of a dynamic host volume, by fixed reason code.
	hostVolumeMetricPlanRejected = []string{"nomad", "host_volume", "plan_rejected"}
)

// Label names.
const (
	hostVolumeLabelOperation = "operation"
	hostVolumeLabelOutcome   = "outcome"
	hostVolumeLabelNamespace = "namespace"
	hostVolumeLabelState     = "state"
	hostVolumeLabelReason    = "reason"
)

// Reconciler outcomes. A settled volume uses the outcome of its audit line
// (ready, failed or removed); retry and version_gate count an attempt that
// settled nothing.
const (
	hostVolumeReconcileRetry       = "retry"
	hostVolumeReconcileVersionGate = "version_gate"
	hostVolumeReconcileOther       = "other"
)

// hostVolumeReconcileOutcomes is the closed set of reconciler outcomes.
var hostVolumeReconcileOutcomes = []string{
	hostVolumeOutcomeReady, hostVolumeOutcomeFailed, hostVolumeOutcomeRemoved,
	hostVolumeReconcileRetry, hostVolumeReconcileVersionGate, hostVolumeReconcileOther,
}

// hostVolumeStateOther is the state label of a volume whose state is none of
// the known ones.
const hostVolumeStateOther = "other"

// hostVolumeMetricStates is the closed set of state labels. The gauge of each
// is published, with 0 when no volume is in it, so a volume that leaves a state
// is seen to leave it.
var hostVolumeMetricStates = []string{
	string(structs.DynamicHostVolumeStateRequested),
	string(structs.DynamicHostVolumeStatePending),
	string(structs.DynamicHostVolumeStateReady),
	string(structs.DynamicHostVolumeStateUnavailable),
	string(structs.DynamicHostVolumeStateDeleting),
	string(structs.DynamicHostVolumeStateFailed),
	hostVolumeStateOther,
}

func hostVolumeStateLabel(st structs.DynamicHostVolumeState) string {
	for _, known := range hostVolumeMetricStates {
		if string(st) == known && known != hostVolumeStateOther {
			return known
		}
	}
	return hostVolumeStateOther
}

// Reason codes of a plan rejection. The prose the plan applier returns names
// the rule in words; the label is the short code.
const (
	hostVolumePlanUnusable = "unusable"
	hostVolumePlanWriter   = "writer"
	hostVolumePlanSticky   = "sticky"
)

// hostVolumePlanRejectCodes maps the reason of a plan rejection to its code.
// A reason that is not here is not a host volume rejection and is not counted.
var hostVolumePlanRejectCodes = map[string]string{
	planRejectDynamicHostVolumeUnusable: hostVolumePlanUnusable,
	planRejectDynamicHostVolumeWriter:   hostVolumePlanWriter,
	planRejectDynamicHostVolumeSticky:   hostVolumePlanSticky,
}

// countHostVolumePlanRejection counts a node plan refused for the reason, when
// the reason is one of a dynamic host volume.
func countHostVolumePlanRejection(reason string) {
	code, ok := hostVolumePlanRejectCodes[reason]
	if !ok {
		return
	}
	metrics.IncrCounterWithLabels(hostVolumeMetricPlanRejected, 1,
		[]metrics.Label{{Name: hostVolumeLabelReason, Value: code}})
}

// countHostVolumeOperation counts one operation with its outcome.
func countHostVolumeOperation(op, outcome string) {
	metrics.IncrCounterWithLabels(hostVolumeMetricOperation, 1, []metrics.Label{
		{Name: hostVolumeLabelOperation, Value: op},
		{Name: hostVolumeLabelOutcome, Value: outcome},
	})
}

// countHostVolumeReconcile counts one outcome of the reconciler. An outcome
// outside the closed set is counted as other.
func countHostVolumeReconcile(outcome string) {
	known := false
	for _, o := range hostVolumeReconcileOutcomes {
		known = known || o == outcome
	}
	if !known {
		outcome = hostVolumeReconcileOther
	}
	metrics.IncrCounterWithLabels(hostVolumeMetricReconcile, 1,
		[]metrics.Label{{Name: hostVolumeLabelOutcome, Value: outcome}})
}

// publishHostVolumeMetrics publishes the volume and claim gauges every stats
// interval until stopCh closes. It is started by the leader only.
func (s *Server) publishHostVolumeMetrics(stopCh chan struct{}) {
	timer := time.NewTimer(0)
	defer timer.Stop()

	// The namespaces that have held a volume or a claim since this leader
	// started. They keep reporting 0 once empty: a gauge that is no longer
	// written keeps its last value in the sink, so a namespace whose volumes
	// are all gone would otherwise report them for ever.
	seen := make(map[string]struct{})
	for {
		select {
		case <-stopCh:
			return
		case <-timer.C:
			timer.Reset(s.config.StatsCollectionInterval)
			s.publishHostVolumeGauges(seen)
		}
	}
}

// publishHostVolumeGauges writes one pass of the gauges. Only the leader does:
// a follower has the same state, and every server reporting it would multiply
// the figures of the cluster.
func (s *Server) publishHostVolumeGauges(seen map[string]struct{}) {
	if !s.IsLeader() {
		return
	}
	snap, err := s.State().Snapshot()
	if err != nil {
		s.logger.Error("failed to get state", "error", err)
		return
	}
	volumes := make(map[string]map[string]int)
	claims := make(map[string]int)

	iter, err := snap.DynamicHostVolumes(nil)
	if err != nil {
		s.logger.Error("failed to list dynamic host volumes", "error", err)
		return
	}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		vol := raw.(*structs.DynamicHostVolume)
		if volumes[vol.Namespace] == nil {
			volumes[vol.Namespace] = make(map[string]int)
		}
		volumes[vol.Namespace][hostVolumeStateLabel(vol.State)]++
		seen[vol.Namespace] = struct{}{}
	}
	citer, err := snap.DynamicHostVolumeClaims(nil)
	if err != nil {
		s.logger.Error("failed to list dynamic host volume claims", "error", err)
		return
	}
	for raw := citer.Next(); raw != nil; raw = citer.Next() {
		claim := raw.(*structs.DynamicHostVolumeClaim)
		claims[claim.Namespace]++
		seen[claim.Namespace] = struct{}{}
	}

	for ns := range seen {
		for _, st := range hostVolumeMetricStates {
			metrics.SetGaugeWithLabels(hostVolumeMetricVolumes, float32(volumes[ns][st]), []metrics.Label{
				{Name: hostVolumeLabelNamespace, Value: ns},
				{Name: hostVolumeLabelState, Value: st},
			})
		}
		metrics.SetGaugeWithLabels(hostVolumeMetricClaims, float32(claims[ns]),
			[]metrics.Label{{Name: hostVolumeLabelNamespace, Value: ns}})
	}
}
