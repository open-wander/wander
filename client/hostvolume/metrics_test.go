// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package hostvolume

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/armon/go-metrics"
	"github.com/shoenig/test/must"
)

// The tests that read the metrics sink replace the process-wide sink, so none
// of them runs in parallel. They assert label sets and deltas, never absolute
// counts.

const testMetricsService = "dhvtest"

type metricSeries struct {
	name   string
	labels map[string]string
	value  float64
}

// captureMetrics installs an in-memory sink for the test.
func captureMetrics(t *testing.T) *metrics.InmemSink {
	t.Helper()
	sink := metrics.NewInmemSink(time.Hour, 2*time.Hour)
	cfg := metrics.DefaultConfig(testMetricsService)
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

func labelMap(ls []metrics.Label) map[string]string {
	out := make(map[string]string, len(ls))
	for _, l := range ls {
		out[l.Name] = l.Value
	}
	return out
}

// series returns the counters (summed), gauges (last) and samples (counted)
// of the sink whose name starts with prefix.
func series(sink *metrics.InmemSink, prefix string) (counters, gauges, samples []metricSeries) {
	sum := map[string]*metricSeries{}
	for _, iv := range sink.Data() {
		iv.RLock()
		for _, c := range iv.Counters {
			name := strings.TrimPrefix(c.Name, testMetricsService+".")
			if !strings.HasPrefix(name, prefix) {
				continue
			}
			key := name + "|" + strings.Join(flatten(labelMap(c.Labels)), ",")
			if sum[key] == nil {
				sum[key] = &metricSeries{name: name, labels: labelMap(c.Labels)}
			}
			sum[key].value += float64(c.Count)
		}
		for _, g := range iv.Gauges {
			name := strings.TrimPrefix(g.Name, testMetricsService+".")
			if strings.HasPrefix(name, prefix) {
				gauges = append(gauges, metricSeries{name: name, labels: labelMap(g.Labels), value: float64(g.Value)})
			}
		}
		for _, sm := range iv.Samples {
			name := strings.TrimPrefix(sm.Name, testMetricsService+".")
			if strings.HasPrefix(name, prefix) {
				samples = append(samples, metricSeries{name: name, labels: labelMap(sm.Labels), value: float64(sm.Count)})
			}
		}
		iv.RUnlock()
	}
	for _, s := range sum {
		counters = append(counters, *s)
	}
	return counters, gauges, samples
}

func flatten(m map[string]string) []string {
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

func labelNames(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func findSeries(all []metricSeries, name string, want map[string]string) *metricSeries {
	for i := range all {
		if all[i].name != name || len(all[i].labels) != len(want) {
			continue
		}
		match := true
		for k, v := range want {
			match = match && all[i].labels[k] == v
		}
		if match {
			return &all[i]
		}
	}
	return nil
}

// mustBounded fails when a series carries a label outside the allowed names,
// or a label value that holds one of the forbidden strings: a volume ID or
// name, a path or a parameter value of the test.
func mustBounded(t *testing.T, all []metricSeries, allowed map[string][]string, forbidden []string) {
	t.Helper()
	for _, s := range all {
		names, ok := allowed[s.name]
		must.True(t, ok, must.Sprintf("unexpected metric %s", s.name))
		for _, l := range labelNames(s.labels) {
			must.SliceContains(t, names, l, must.Sprintf("metric %s has label %s", s.name, l))
		}
		for _, v := range s.labels {
			for _, f := range forbidden {
				must.StrNotContains(t, v, f, must.Sprintf("metric %s label value", s.name))
			}
		}
	}
}

// The plugin operation series carry the plugin, the operation and the outcome
// and nothing else, and they are written by every path that runs a plugin.
func TestPluginMetrics_OperationsAreLabelledAndBounded(t *testing.T) {
	sink := captureMetrics(t)
	e := newOpEnv(t)
	good := e.plugin(t, `case "$1" in
fingerprint) echo '{"version":"1.0.0"}' ;;
create) echo "{\"path\":\"$DHV_VOLUMES_DIR/$DHV_VOLUME_ID\"}" ;;
delete) exit 3 ;;
esac`)
	ctx := context.Background()

	must.True(t, Runner{}.Fingerprint(ctx, good).Healthy)
	_, err := e.ops.Create(ctx, good, baseReq())
	must.NoError(t, err)
	asOpError(t, e.ops.Delete(ctx, good, baseReq(), "/srv/v"), OperationDelete, ReasonNonZeroExit)
	_, err = e.ops.CreateBuiltin(ctx, bReq("vol-1", nil))
	must.NoError(t, err)
	must.NoError(t, e.ops.DeleteBuiltin(ctx, bReq("vol-1", nil)))
	// A bad ID is a label of its own, never the value it carried.
	_, err = e.ops.Create(ctx, Candidate{ID: "bad id/../" + e.volumes, Path: good.Path}, baseReq())
	must.Error(t, err)

	counters, _, samples := series(sink, "client.host_volume.plugin.")
	allowed := map[string][]string{
		"client.host_volume.plugin.operation": {"plugin_id", "operation", "outcome"},
		"client.host_volume.plugin.duration":  {"plugin_id", "operation"},
	}
	forbidden := []string{"vol-1", e.volumes, e.plugins, "ns", "node-1", "pool", "disk"}
	mustBounded(t, counters, allowed, forbidden)
	mustBounded(t, samples, allowed, forbidden)

	for _, want := range []map[string]string{
		{"plugin_id": "plug", "operation": "fingerprint", "outcome": "ok"},
		{"plugin_id": "plug", "operation": "create", "outcome": "ok"},
		{"plugin_id": "plug", "operation": "delete", "outcome": "nonzero_exit"},
		{"plugin_id": "mkdir", "operation": "create", "outcome": "ok"},
		{"plugin_id": "mkdir", "operation": "delete", "outcome": "ok"},
		{"plugin_id": "invalid", "operation": "create", "outcome": "invalid_input"},
	} {
		s := findSeries(counters, "client.host_volume.plugin.operation", want)
		must.NotNil(t, s, must.Sprintf("no counter for %v", want))
		must.Eq(t, 1, s.value)
		d := map[string]string{"plugin_id": want["plugin_id"], "operation": want["operation"]}
		must.NotNil(t, findSeries(samples, "client.host_volume.plugin.duration", d), must.Sprintf("no duration for %v", d))
	}
}

// A reason that is not one of the known codes is counted as other, so a new
// or unexpected value can never become a label.
func TestPluginMetrics_UnknownReasonIsOther(t *testing.T) {
	must.Eq(t, OutcomeOK, outcomeOf(nil))
	must.Eq(t, ReasonTimeout, outcomeOf(opErr(OperationCreate, ReasonTimeout, "")))
	must.Eq(t, OutcomeOther, outcomeOf(opErr(OperationCreate, "/etc/secret path", "")))
	must.Eq(t, OutcomeOther, outcomeOf(context.Canceled))
}

// Plugin health and tombstones are gauges with a fixed label set.
func TestPluginMetrics_HealthAndTombstoneGauges(t *testing.T) {
	sink := captureMetrics(t)
	PublishPluginHealth(2, 1)
	e := newMgrEnv(t)
	e.installPlugin()
	m := e.manager()
	_, err := m.Create(ctx5(t), "plug", e.req("vol-a", "data"))
	must.NoError(t, err)
	must.NoError(t, m.Delete(ctx5(t), delReq("vol-a")))

	_, gauges, _ := series(sink, "client.host_volume.")
	mustBounded(t, gauges, map[string][]string{
		"client.host_volume.plugins":    {"state"},
		"client.host_volume.tombstones": {"kind"},
	}, []string{"vol-a", "data", e.volumes})

	h := findSeries(gauges, "client.host_volume.plugins", map[string]string{"state": "healthy"})
	u := findSeries(gauges, "client.host_volume.plugins", map[string]string{"state": "unhealthy"})
	must.NotNil(t, h)
	must.NotNil(t, u)
	must.Eq(t, 2, h.value)
	must.Eq(t, 1, u.value)

	var active, unreadable float64 = -1, -1
	for _, g := range gauges {
		if g.name != "client.host_volume.tombstones" {
			continue
		}
		switch g.labels["kind"] {
		case "active":
			active = g.value
		case "unreadable":
			unreadable = g.value
		}
	}
	must.Eq(t, 1, active)
	must.Eq(t, 0, unreadable)
}

func TestSanitize_TruncationMarker(t *testing.T) {
	long := strings.Repeat("x", 400)
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"short", "plain", "plain"},
		{"exactly the cap", strings.Repeat("x", MaxDiagDetail), strings.Repeat("x", MaxDiagDetail)},
		{"over the cap", long, strings.Repeat("x", MaxDiagDetail-len(truncationMarker)) + truncationMarker},
		{"trailing blanks past the cap are not a cut", strings.Repeat("x", MaxDiagDetail) + strings.Repeat(" \n\t", 20), strings.Repeat("x", MaxDiagDetail)},
		{"trailing control bytes past the cap are not a cut", strings.Repeat("x", MaxDiagDetail) + "\x00\x01\x1b", strings.Repeat("x", MaxDiagDetail)},
		{"trailing blanks within the cap", "abc   \n", "abc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitize([]byte(tc.in))
			must.Eq(t, tc.want, got)
			must.LessEq(t, MaxDiagDetail, len(got))
		})
	}

	t.Run("rune boundary", func(t *testing.T) {
		// Two-byte runes: the cap falls inside one, so the rest is dropped.
		got := sanitize([]byte(strings.Repeat("é", 200)))
		must.True(t, utf8.ValidString(got))
		must.True(t, strings.HasSuffix(got, truncationMarker))
		must.LessEq(t, MaxDiagDetail, len(got))
	})
	t.Run("one rune over the cap", func(t *testing.T) {
		in := strings.Repeat("x", MaxDiagDetail-1) + "é"
		got := sanitize([]byte(in))
		must.True(t, strings.HasSuffix(got, truncationMarker))
		must.LessEq(t, MaxDiagDetail, len(got))
	})
}
