// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"errors"
	"testing"

	plugin "github.com/hashicorp/go-plugin"
	"github.com/open-wander/wander/admission/proto"
)

// testClient serves a controller over go-plugin's in-memory gRPC connection
// and returns a client for it, so a test exercises the same path a plugin
// binary takes without building one.
func testClient(t *testing.T, impl proto.AdmissionServiceServer) proto.AdmissionServiceClient {
	t.Helper()

	client, server := plugin.TestPluginGRPCConn(t, PluginMap(impl))
	t.Cleanup(func() {
		// Stopped before the client is closed: closing the client sends a
		// shutdown whose handler stops the server from the goroutine serving
		// it, and two goroutines inside GRPCServer.Stop race on the broker it
		// clears. A stopped server dispatches no handler.
		server.Stop()
		_ = client.Close()
	})

	raw, err := client.Dispense(PluginName)
	if err != nil {
		t.Fatalf("dispensing %q: %v", PluginName, err)
	}
	dispensed, ok := raw.(proto.AdmissionServiceClient)
	if !ok {
		t.Fatalf("dispensed %T, want an AdmissionServiceClient", raw)
	}
	return dispensed
}

func TestPlugin_RoundTrip(t *testing.T) {
	t.Parallel()

	const patch = `[{"op":"add","path":"/Meta/team","value":"platform"}]`

	var gotJob []byte
	mock := &MockController{
		DescribeFunc: func(_ context.Context, req *proto.DescribeRequest) (*proto.DescribeResponse, error) {
			if len(req.GetServerProtocolVersions()) == 0 {
				return nil, errors.New("the server reported no protocol version")
			}
			return &proto.DescribeResponse{
				Name:             "test",
				Version:          "0.1.0",
				ProtocolVersions: []uint32{ProtocolVersion1},
				Roles:            []string{RoleMutate, RoleValidate},
				Operations:       []string{OperationRegister},
			}, nil
		},
		MutateFunc: func(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
			gotJob = req.GetAdmission().GetJobJson()
			return &proto.MutateResponse{
				Patch:    []byte(patch),
				Warnings: []string{"a warning"},
			}, nil
		},
		ValidateFunc: func(_ context.Context, _ *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			return &proto.ValidateResponse{
				Violations: []*proto.Violation{{Code: "team_label_required", Message: "no team label"}},
			}, nil
		},
	}

	client := testClient(t, mock)
	ctx := context.Background()

	desc, err := client.Describe(ctx, &proto.DescribeRequest{
		ServerProtocolVersions: []uint32{ProtocolVersion1},
	})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	if desc.GetName() != "test" || desc.GetVersion() != "0.1.0" {
		t.Fatalf("Describe reported %q %q", desc.GetName(), desc.GetVersion())
	}
	if v, ok := NegotiateProtocolVersion([]uint32{ProtocolVersion1}, desc.GetProtocolVersions()); !ok || v != ProtocolVersion1 {
		t.Fatalf("negotiated %d, %v", v, ok)
	}
	if !WantsOperation(desc.GetOperations(), OperationRegister) {
		t.Error("the controller should want register")
	}
	if WantsOperation(desc.GetOperations(), OperationScale) {
		t.Error("the controller should not want scale")
	}

	mut, err := client.Mutate(ctx, &proto.MutateRequest{Admission: &proto.AdmissionRequest{
		RequestId:  "req",
		ObjectKind: ObjectKindJob,
		Operation:  OperationRegister,
		JobJson:    []byte(`{"ID":"example","Meta":{}}`),
		Context: &proto.RequestContext{
			Namespace: "default",
			Region:    "global",
			Identity: &proto.RequestContext_AclToken{AclToken: &proto.AclTokenIdentity{
				AccessorId: "accessor",
				Type:       "client",
				Policies:   []string{"submit"},
			}},
		},
	}})
	if err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	if string(mut.GetPatch()) != patch {
		t.Fatalf("Mutate returned the patch %s", mut.GetPatch())
	}
	if len(mut.GetWarnings()) != 1 {
		t.Fatalf("Mutate returned %d warnings", len(mut.GetWarnings()))
	}
	if string(gotJob) != `{"ID":"example","Meta":{}}` {
		t.Fatalf("the controller received the job %s", gotJob)
	}

	val, err := client.Validate(ctx, &proto.ValidateRequest{Admission: &proto.AdmissionRequest{
		RequestId: "req",
		Operation: OperationRegister,
		JobJson:   []byte(`{"ID":"example"}`),
	}})
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(val.GetViolations()) != 1 || val.GetViolations()[0].GetCode() != "team_label_required" {
		t.Fatalf("Validate returned %v", val.GetViolations())
	}
}

// TestPlugin_ScaleAndDispatchDetails checks that the dedicated scale and
// dispatch fields survive the wire, since a controller must not have to work
// out a count change by comparing jobs.
func TestPlugin_ScaleAndDispatchDetails(t *testing.T) {
	t.Parallel()

	var got *proto.AdmissionRequest
	client := testClient(t, &MockController{
		ValidateFunc: func(_ context.Context, req *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			got = req.GetAdmission()
			return &proto.ValidateResponse{}, nil
		},
	})

	if _, err := client.Validate(context.Background(), &proto.ValidateRequest{
		Admission: &proto.AdmissionRequest{
			Operation: OperationScale,
			Scale: &proto.ScaleDetails{
				Groups:   []*proto.GroupCountChange{{Group: "web", PreviousCount: 3, Count: 50}},
				Message:  "scaling up",
				MetaJson: []byte(`{"source":"autoscaler","confidence":0.9}`),
			},
		},
	}); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(got.GetScale().GetGroups()) != 1 {
		t.Fatalf("scale carried %d groups", len(got.GetScale().GetGroups()))
	}
	group := got.GetScale().GetGroups()[0]
	if group.GetGroup() != "web" || group.GetPreviousCount() != 3 || group.GetCount() != 50 {
		t.Fatalf("scale carried %+v", group)
	}
	if string(got.GetScale().GetMetaJson()) != `{"source":"autoscaler","confidence":0.9}` {
		t.Fatalf("scale carried the meta %s", got.GetScale().GetMetaJson())
	}

	if _, err := client.Validate(context.Background(), &proto.ValidateRequest{
		Admission: &proto.AdmissionRequest{
			Operation: OperationDispatch,
			Dispatch: &proto.DispatchDetails{
				ParentJobId: "parent",
				Meta:        map[string]string{"key": "value"},
				PayloadSize: 1024,
			},
		},
	}); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if got.GetDispatch().GetParentJobId() != "parent" || got.GetDispatch().GetPayloadSize() != 1024 {
		t.Fatalf("dispatch carried %+v", got.GetDispatch())
	}
	if got.GetDispatch().GetMeta()["key"] != "value" {
		t.Fatalf("dispatch carried the meta %v", got.GetDispatch().GetMeta())
	}
}

// TestPlugin_ErrorsReachTheServer checks that a controller's error arrives as
// a call error, which is what the failure policy acts on.
func TestPlugin_ErrorsReachTheServer(t *testing.T) {
	t.Parallel()

	client := testClient(t, &MockController{
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			return nil, errors.New("the policy file is unreadable")
		},
	})

	_, err := client.Mutate(context.Background(), &proto.MutateRequest{
		Admission: &proto.AdmissionRequest{Operation: OperationRegister},
	})
	if err == nil {
		t.Fatal("Mutate should have returned an error")
	}
}

// TestHandshakeIsWanderOwned guards the decision that admission plugins do not
// share the inherited driver plugin handshake: a driver binary must not be
// configurable as a controller, or the reverse.
func TestHandshakeIsWanderOwned(t *testing.T) {
	t.Parallel()

	if Handshake.MagicCookieKey != "WANDER_ADMISSION_PLUGIN_COOKIE" {
		t.Errorf("the handshake cookie key is %q", Handshake.MagicCookieKey)
	}
	if Handshake.MagicCookieKey == "NOMAD_PLUGIN_MAGIC_COOKIE" {
		t.Error("the handshake must not be the inherited driver plugin handshake")
	}
	if len(Handshake.MagicCookieValue) != 64 {
		t.Errorf("the handshake cookie value is %d characters", len(Handshake.MagicCookieValue))
	}
	if Handshake.ProtocolVersion != 1 {
		t.Errorf("the go-plugin protocol version is %d", Handshake.ProtocolVersion)
	}
}
