// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bytes"
	"context"
	"testing"

	jsonpatch "github.com/evanphx/json-patch/v5"
	plugin "github.com/hashicorp/go-plugin"

	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/conformance"
	"github.com/open-wander/wander/admission/proto"
)

func mutate(t *testing.T, c *controller, job []byte) []byte {
	t.Helper()

	resp, err := c.Mutate(context.Background(), &proto.MutateRequest{
		Admission: &proto.AdmissionRequest{JobJson: job},
	})
	if err != nil {
		t.Fatalf("mutate: %v", err)
	}
	return resp.GetPatch()
}

// TestMutateIsDeterministic is the rule every controller has to follow: asked
// again about its own output it answers with an empty patch. Without it every
// run of an unchanged job writes a new job version.
func TestMutateIsDeterministic(t *testing.T) {
	t.Setenv(envPatch, `[{"op":"add","path":"/Meta","value":{"example":"yes"}}]`)

	c := &controller{}
	job := []byte(`{"ID":"example","Name":"example"}`)

	first := mutate(t, c, job)
	if len(bytes.TrimSpace(first)) == 0 {
		t.Fatal("the first call returned no patch")
	}

	decoded, err := jsonpatch.DecodePatch(first)
	if err != nil {
		t.Fatalf("decoding the patch: %v", err)
	}
	patched, err := decoded.Apply(job)
	if err != nil {
		t.Fatalf("applying the patch: %v", err)
	}

	if second := mutate(t, c, patched); len(bytes.TrimSpace(second)) != 0 {
		t.Fatalf("a second call over the controller's own output returned %s", second)
	}
}

// TestMutateWithoutAPatchChangesNothing is the default configuration: a
// controller that only validates.
func TestMutateWithoutAPatchChangesNothing(t *testing.T) {
	c := &controller{}
	if patch := mutate(t, c, []byte(`{"ID":"example"}`)); len(patch) != 0 {
		t.Fatalf("an unconfigured controller returned the patch %s", patch)
	}
}

// TestMutateWarnsAboutAPatchThatDoesNotApply covers a patch configured for
// jobs that look different from this one. Failing every submission with the
// same error would be less use than saying so.
func TestMutateWarnsAboutAPatchThatDoesNotApply(t *testing.T) {
	t.Setenv(envPatch, `[{"op":"remove","path":"/Meta/absent"}]`)

	c := &controller{}
	resp, err := c.Mutate(context.Background(), &proto.MutateRequest{
		Admission: &proto.AdmissionRequest{JobJson: []byte(`{"ID":"example"}`)},
	})
	if err != nil {
		t.Fatalf("mutate: %v", err)
	}
	if len(resp.GetPatch()) != 0 {
		t.Fatalf("returned a patch that does not apply: %s", resp.GetPatch())
	}
	if len(resp.GetWarnings()) != 1 {
		t.Fatalf("expected one warning, got %v", resp.GetWarnings())
	}
}

// TestMutateRefusesAPatchThatIsNotAPatch is a configuration error, which is
// the operator's to fix.
func TestMutateRefusesAPatchThatIsNotAPatch(t *testing.T) {
	t.Setenv(envPatch, `not a patch`)

	c := &controller{}
	_, err := c.Mutate(context.Background(), &proto.MutateRequest{
		Admission: &proto.AdmissionRequest{JobJson: []byte(`{"ID":"example"}`)},
	})
	if err == nil {
		t.Fatal("expected an error for a patch that cannot be read")
	}
}

// TestTheExampleConforms runs the kit the documentation tells a controller
// author to run. It is the example's main lesson: a controller is checked
// against what a server expects of it, with a job in the shape a server sends
// it, rather than against a job its author made up.
func TestTheExampleConforms(t *testing.T) {
	t.Setenv(envPatch, `[{"op":"add","path":"/Meta","value":{"example":"yes"}}]`)

	client, server := plugin.TestPluginGRPCConn(t, admission.PluginMap(&controller{}))
	t.Cleanup(func() {
		server.Stop()
		_ = client.Close()
	})

	raw, err := client.Dispense(admission.PluginName)
	if err != nil {
		t.Fatalf("dispensing: %v", err)
	}

	report, err := conformance.Run(context.Background(), raw.(proto.AdmissionServiceClient),
		conformance.Options{})
	if err != nil {
		t.Fatalf("conformance: %v", err)
	}
	if err := report.Err(); err != nil {
		t.Fatalf("the example controller does not conform: %v", err)
	}
}
