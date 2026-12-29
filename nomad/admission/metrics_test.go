// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/armon/go-metrics"
	"github.com/shoenig/test/must"

	protocol "github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// The tests in this file replace the process-wide metrics sink, so none of
// them runs in parallel.

const metricsService = "admissiontest"

// captureMetrics points the process-wide sink at an in-memory one for the rest
// of the test.
func captureMetrics(t *testing.T) *metrics.InmemSink {
	t.Helper()

	sink := metrics.NewInmemSink(time.Hour, 2*time.Hour)
	cfg := metrics.DefaultConfig(metricsService)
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

// counterKeys is every counter the sink saw, as "name{label=value,...}", so a
// test can say which series must and must not be there.
func counterKeys(t *testing.T, sink *metrics.InmemSink) []string {
	t.Helper()

	var keys []string
	for _, iv := range sink.Data() {
		iv.RLock()
		for _, c := range iv.Counters {
			var parts []string
			for _, l := range c.Labels {
				parts = append(parts, l.Name+"="+l.Value)
			}
			slices.Sort(parts)
			keys = append(keys, strings.TrimPrefix(c.Name, metricsService+".")+
				"{"+strings.Join(parts, ",")+"}")
		}
		iv.RUnlock()
	}
	slices.Sort(keys)
	return keys
}

// TestMetrics_DualRoleControllerIsCountedPerCall checks the labels of a
// controller that both mutates and validates. The record holds one entry for
// the two calls, which is what an auditor wants, but each call is its own
// series: a validate that found nothing wrong is not the mutation the same
// controller made a moment earlier.
func TestMetrics_DualRoleControllerIsCountedPerCall(t *testing.T) {
	sink := captureMetrics(t)

	controller := &TestController{
		ControllerName: "both",
		Roles:          protocol.Roles,
		MutateFunc:     patching(`[{"op":"add","path":"/Meta/patched","value":"yes"}]`),
	}
	stage := TestStage(testLogger(t), controller)

	rctx := registerContext()
	job, _, err := stage.Mutate(rctx, mock.Job())
	must.NoError(t, err)
	_, err = stage.Validate(rctx, job)
	must.NoError(t, err)

	keys := counterKeys(t, sink)
	must.SliceContains(t, keys,
		"wander.admission.calls{call=mutate,controller=both,operation=register,result=mutated}")
	must.SliceContains(t, keys,
		"wander.admission.calls{call=validate,controller=both,operation=register,result=passed}")
	must.SliceNotContains(t, keys,
		"wander.admission.calls{call=validate,controller=both,operation=register,result=mutated}")

	// One entry for the controller, which still says what it did to the job.
	record := rctx.Record("fingerprint", "web")
	must.Len(t, 1, record.Controllers)
	must.Eq(t, structs.AdmissionResultMutated, record.Controllers[0].Result)
}

// TestMetrics_IgnoredFailureCountsAsASkip checks that a controller excused by
// its failure policy is counted as skipped. An operator who set the policy to
// ignore needs the count to see how often the rules are not being applied; the
// warning on the submission alone is seen by the submitter and nobody else.
func TestMetrics_IgnoredFailureCountsAsASkip(t *testing.T) {
	sink := captureMetrics(t)

	controller := &TestController{
		ControllerName: "flaky",
		Policy:         config.AdmissionFailurePolicyIgnore,
		Roles:          protocol.Roles,
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			return nil, context.DeadlineExceeded
		},
		ValidateFunc: func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			return nil, context.DeadlineExceeded
		},
	}
	stage := TestStage(testLogger(t), controller)

	rctx := registerContext()
	job, warnings, err := stage.Mutate(rctx, mock.Job())
	must.NoError(t, err)
	must.Len(t, 1, warnings)
	_, err = stage.Validate(rctx, job)
	must.NoError(t, err)

	keys := counterKeys(t, sink)
	must.SliceContains(t, keys,
		"wander.admission.skips{controller=flaky,operation=register,reason=failure_policy}")
}

// TestMetrics_SkippedNamespaceIsCounted is the other reason a controller is
// not asked.
func TestMetrics_SkippedNamespaceIsCounted(t *testing.T) {
	sink := captureMetrics(t)

	controller := &TestController{
		ControllerName: "elsewhere",
		Roles:          protocol.Roles,
		Skip:           []string{"default"},
	}
	stage := TestStage(testLogger(t), controller)

	_, _, err := stage.Mutate(registerContext(), mock.Job())
	must.NoError(t, err)

	must.SliceContains(t, counterKeys(t, sink),
		"wander.admission.skips{controller=elsewhere,operation=register,reason=namespace}")
}
