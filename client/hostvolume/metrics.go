// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package hostvolume

import (
	"errors"
	"slices"
	"time"

	"github.com/armon/go-metrics"

	hvstate "github.com/open-wander/wander/client/hostvolume/state"
)

// Metrics of the client side of dynamic host volumes. The labels come from
// closed sets. The plugin ID is the one label that is not a constant: it is
// used only for a plugin that was found in the plugin directory or is the
// built-in one, and a plugin ID is at most MaxIDLen characters from a fixed
// alphabet, with at most the plugin cap of them discovered. Nothing else,
// such as a node ID, a volume ID or name, a path, a parameter or an error
// text, is ever a label. The reference table is in
// docs/compatibility/dynamic-host-volumes-provenance.md.
var (
	// MetricPluginDuration is the time a plugin operation took, in
	// milliseconds, labelled by plugin_id and operation.
	MetricPluginDuration = []string{"client", "host_volume", "plugin", "duration"}

	// MetricPluginOperation counts plugin operations, labelled by plugin_id,
	// operation and outcome.
	MetricPluginOperation = []string{"client", "host_volume", "plugin", "operation"}

	// MetricPlugins is a gauge of the discovered plugins by health, labelled by
	// state (healthy or unhealthy).
	MetricPlugins = []string{"client", "host_volume", "plugins"}

	// MetricTombstones is a gauge of the marks of deleted volumes, labelled by
	// kind (active or unreadable).
	MetricTombstones = []string{"client", "host_volume", "tombstones"}
)

// Label names and fixed values.
const (
	MetricLabelPluginID  = "plugin_id"
	MetricLabelOperation = "operation"
	MetricLabelOutcome   = "outcome"
	MetricLabelState     = "state"
	MetricLabelKind      = "kind"

	OutcomeOK    = "ok"
	OutcomeOther = "other"

	// pluginIDInvalid is the plugin ID label of an ID that is not valid, so a
	// bad value is never a label.
	pluginIDInvalid = "invalid"

	PluginStateHealthy   = "healthy"
	PluginStateUnhealthy = "unhealthy"

	TombstoneActive     = "active"
	TombstoneUnreadable = "unreadable"
)

// knownOutcomes is the closed set of reason codes an operation outcome can
// take. A reason not in it is counted as other.
var knownOutcomes = []string{
	ReasonListFailed, ReasonTooManyPlugins, ReasonNotExecutable, ReasonInvalidID, ReasonReservedID,
	ReasonStartFailed, ReasonTimeout, ReasonCanceled, ReasonOutputTooLarge, ReasonNonZeroExit,
	ReasonInvalidOutput, ReasonInvalidVersion, ReasonUnsupportedOS,
	ReasonInvalidInput, ReasonInvalidPath, ReasonVolumeKindConflict, ReasonRegistrationMismatch,
	ReasonCreateMismatch, ReasonDeleteMismatch, ReasonVolumeInUse, ReasonFilesystem,
	hvstate.ReasonPluginUnavailable, hvstate.ReasonRestoreFailed, hvstate.ReasonPathChanged,
}

// outcomeOf returns the outcome label of an operation result.
func outcomeOf(err error) string {
	if err == nil {
		return OutcomeOK
	}
	if oe, ok := errors.AsType[*OpError](err); ok {
		return outcomeLabel(oe.Reason)
	}
	return OutcomeOther
}

func outcomeLabel(reason string) string {
	if slices.Contains(knownOutcomes, reason) {
		return reason
	}
	return OutcomeOther
}

// observePluginOp records the duration and the outcome of one plugin
// operation.
func observePluginOp(pluginID, op, outcome string, start time.Time) {
	if pluginID != BuiltinMkdirID && ValidateID(pluginID) != nil {
		pluginID = pluginIDInvalid
	}
	labels := []metrics.Label{
		{Name: MetricLabelPluginID, Value: pluginID},
		{Name: MetricLabelOperation, Value: op},
	}
	metrics.MeasureSinceWithLabels(MetricPluginDuration, start, labels)
	metrics.IncrCounterWithLabels(MetricPluginOperation, 1, append(labels,
		metrics.Label{Name: MetricLabelOutcome, Value: outcome}))
}

// PublishPluginHealth sets the gauges of the discovered plugins.
func PublishPluginHealth(healthy, unhealthy int) {
	metrics.SetGaugeWithLabels(MetricPlugins, float32(healthy), []metrics.Label{{Name: MetricLabelState, Value: PluginStateHealthy}})
	metrics.SetGaugeWithLabels(MetricPlugins, float32(unhealthy), []metrics.Label{{Name: MetricLabelState, Value: PluginStateUnhealthy}})
}

// PublishTombstones sets the gauges of the marks of deleted volumes.
func PublishTombstones(active, unreadable int) {
	metrics.SetGaugeWithLabels(MetricTombstones, float32(active), []metrics.Label{{Name: MetricLabelKind, Value: TombstoneActive}})
	metrics.SetGaugeWithLabels(MetricTombstones, float32(unreadable), []metrics.Label{{Name: MetricLabelKind, Value: TombstoneUnreadable}})
}
