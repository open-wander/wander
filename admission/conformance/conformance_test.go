// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	plugin "github.com/hashicorp/go-plugin"
	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
)

// errUnknownField stands for a controller that refuses a job carrying a field
// it does not know.
var errUnknownField = errors.New("unknown field")

func testClient(t *testing.T, impl proto.AdmissionServiceServer) proto.AdmissionServiceClient {
	t.Helper()

	client, server := plugin.TestPluginGRPCConn(t, admission.PluginMap(impl))
	t.Cleanup(func() {
		// The server is stopped before the client is closed. Closing the
		// client sends a shutdown over the connection, whose handler stops the
		// server from the goroutine serving it, and two goroutines inside
		// GRPCServer.Stop race on the broker it clears. A stopped server
		// dispatches no handler, so this way it is stopped exactly once.
		server.Stop()
		_ = client.Close()
	})

	raw, err := client.Dispense(admission.PluginName)
	if err != nil {
		t.Fatalf("dispensing: %v", err)
	}
	return raw.(proto.AdmissionServiceClient)
}

// describing is a Describe answer with both roles, every operation and the
// protocol version this module defines.
func describing() func(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
	return func(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
		return &proto.DescribeResponse{
			Name:             "conforming",
			Version:          "0.1.0",
			ProtocolVersions: []uint32{admission.ProtocolVersion1},
			Roles:            []string{admission.RoleMutate, admission.RoleValidate},
		}, nil
	}
}

// addMeta is a deterministic mutator: it adds a meta label once and returns an
// empty patch when the label is already there.
func addMeta() func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
	return func(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
		meta, err := metaOf(req.GetAdmission().GetJobJson())
		if err != nil {
			return nil, err
		}
		if _, set := meta["team"]; set {
			return &proto.MutateResponse{}, nil
		}
		if meta == nil {
			// A server sends a job's unset map as null, so there is nothing to
			// add a member to; the field itself is added instead. A controller
			// that gets this wrong is what the kit's own job exists to catch.
			return &proto.MutateResponse{
				Patch: []byte(`[{"op":"add","path":"/Meta","value":{"team":"platform"}}]`),
			}, nil
		}
		return &proto.MutateResponse{
			Patch: []byte(`[{"op":"add","path":"/Meta/team","value":"platform"}]`),
		}, nil
	}
}

// metaOf returns a job's Meta, which is nil when the server sent it as null.
func metaOf(job []byte) (map[string]string, error) {
	var doc struct {
		Meta map[string]string
	}
	if err := json.Unmarshal(job, &doc); err != nil {
		return nil, err
	}
	return doc.Meta, nil
}

func resultFor(t *testing.T, report *Report, name string) Result {
	t.Helper()
	for _, res := range report.Results {
		if res.Name == name {
			return res
		}
	}
	t.Fatalf("the report holds no %q result; it holds %v", name, report.Results)
	return Result{}
}

func TestRun_ConformingController(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc:   addMeta(),
	})

	report, err := Run(context.Background(), client, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := report.Err(); err != nil {
		t.Fatalf("a conforming controller failed: %v", err)
	}
	if report.Describe.GetName() != "conforming" {
		t.Fatalf("the report describes %q", report.Describe.GetName())
	}
	for _, res := range report.Results {
		if res.Skipped {
			t.Errorf("%s was skipped: %s", res.Name, res.Reason)
		}
	}
}

func TestRun_NoProtocolVersionInCommon(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: func(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
			return &proto.DescribeResponse{
				Name:             "ahead",
				ProtocolVersions: []uint32{99},
				Roles:            []string{admission.RoleValidate},
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := resultFor(t, report, "describe")
	if res.Err == nil {
		t.Fatal("describe should have failed")
	}
	if !strings.Contains(res.Err.Error(), "none of which the server speaks") {
		t.Fatalf("describe failed with %v", res.Err)
	}
}

func TestRun_NoKnownRole(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: func(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
			return &proto.DescribeResponse{
				Name:             "observer",
				ProtocolVersions: []uint32{admission.ProtocolVersion1},
				Roles:            []string{"observe"},
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if resultFor(t, report, "describe").Err == nil {
		t.Fatal("a controller with no known role should fail describe")
	}
	// The calls are out of scope, and are skipped rather than passed, so that
	// a run cannot look clean because the controller does nothing.
	if !resultFor(t, report, "mutate_determinism").Skipped {
		t.Error("mutate_determinism should have been skipped")
	}
	if !resultFor(t, report, "concurrency").Skipped {
		t.Error("concurrency should have been skipped")
	}
}

func TestRun_NonDeterministicMutator(t *testing.T) {
	t.Parallel()

	// Counted atomically: the kit calls a controller concurrently, which is
	// the whole point of one of its checks.
	var calls atomic.Int64
	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			seen := calls.Add(1)
			// A counter in the patch value is the mistake this check exists
			// for: every run of an unchanged job writes a new job version.
			return &proto.MutateResponse{
				Patch: json.RawMessage(`[{"op":"add","path":"/Meta","value":{"seen":"` +
					strconv.FormatInt(seen, 10) + `"}}]`),
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := resultFor(t, report, "mutate_determinism")
	if res.Err == nil {
		t.Fatal("a non-deterministic mutator should fail the determinism check")
	}
	if !strings.Contains(res.Err.Error(), "it must be empty") {
		t.Fatalf("the determinism check failed with %v", res.Err)
	}
}

func TestRun_MutatorThatDropsUnknownFields(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			// Removing a field it does not know is what a controller that
			// answers with a whole document, rather than a patch, does by
			// accident.
			return &proto.MutateResponse{
				Patch: []byte(`[{"op":"remove","path":"/` + unknownField + `"}]`),
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := resultFor(t, report, "unknown_fields")
	if res.Err == nil {
		t.Fatal("dropping an unknown field should fail")
	}
	if !strings.Contains(res.Err.Error(), "must not touch fields it does not know") {
		t.Fatalf("the unknown field check failed with %v", res.Err)
	}
}

func TestRun_MutatorThatFailsOnUnknownFields(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
			var doc map[string]json.RawMessage
			if err := json.Unmarshal(req.GetAdmission().GetJobJson(), &doc); err != nil {
				return nil, err
			}
			for key := range doc {
				if key == unknownField {
					return nil, errUnknownField
				}
			}
			return &proto.MutateResponse{}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if resultFor(t, report, "unknown_fields").Err == nil {
		t.Fatal("failing on an unknown field should fail the check")
	}
}

func TestRun_OperationLeftOutIsSkipped(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: func(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
			return &proto.DescribeResponse{
				Name:             "registers-only",
				ProtocolVersions: []uint32{admission.ProtocolVersion1},
				Roles:            []string{admission.RoleValidate},
				Operations:       []string{admission.OperationRegister},
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{Operation: admission.OperationScale})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, name := range []string{"mutate_determinism", "unknown_fields", "concurrency"} {
		if !resultFor(t, report, name).Skipped {
			t.Errorf("%s should have been skipped", name)
		}
	}
	// A run that called the controller for nothing at all is a failure rather
	// than a pass: it tells the author nothing, and a controller whose Describe
	// answer leaves out the operation its author meant to handle would
	// otherwise sail through their test suite.
	err = report.Err()
	if err == nil {
		t.Fatal("a run in which every call was skipped should not pass")
	}
	if !strings.Contains(err.Error(), "no check called the controller") {
		t.Fatalf("the run failed with %v", err)
	}
}

func TestRun_UnknownOperationReported(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: func(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
			return &proto.DescribeResponse{
				Name:             "ahead",
				ProtocolVersions: []uint32{admission.ProtocolVersion1},
				Roles:            []string{admission.RoleValidate},
				Operations:       []string{admission.OperationRegister, "deregister"},
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := resultFor(t, report, "describe")
	if res.Err == nil || !strings.Contains(res.Err.Error(), `unknown operation "deregister"`) {
		t.Fatalf("describe failed with %v", res.Err)
	}
}

func TestRun_NilClient(t *testing.T) {
	t.Parallel()

	if _, err := Run(context.Background(), nil, Options{}); err == nil {
		t.Fatal("a nil client should be an error")
	}
}

func TestEmptyPatch(t *testing.T) {
	t.Parallel()

	cases := []struct {
		patch string
		want  bool
	}{
		{"", true},
		{"  \n", true},
		{"[]", true},
		{`""`, true},
		{"null", true},
		{`[{"op":"add","path":"/Meta","value":{}}]`, false},
	}
	for _, tc := range cases {
		if got := emptyPatch([]byte(tc.patch)); got != tc.want {
			t.Errorf("emptyPatch(%q) = %v, want %v", tc.patch, got, tc.want)
		}
	}
}

func TestDefaultJob_HasTheShapeAServerSends(t *testing.T) {
	t.Parallel()

	var doc map[string]json.RawMessage
	if err := json.Unmarshal(defaultJob, &doc); err != nil {
		t.Fatalf("the kit's own job does not decode: %v", err)
	}

	// A server marshals the job it holds, so a field nobody set is sent as
	// null rather than left out. A controller checked against a job that
	// leaves those keys out passes the kit and then fails on a cluster.
	for _, key := range []string{
		"ID", "Namespace", "Region", "Type", "TaskGroups",
		"Meta", "Constraints", "Periodic", "ParameterizedJob", "Update",
	} {
		if _, ok := doc[key]; !ok {
			t.Errorf("the kit's own job leaves out %q", key)
		}
	}
	if string(doc["Meta"]) != "null" {
		t.Errorf("Meta is %s; a server sends an unset map as null", doc["Meta"])
	}
	if _, ok := doc[unknownField]; ok {
		t.Errorf("the kit's own job should not carry %q; the unknown-fields check puts it there", unknownField)
	}
}

func TestRun_MutateIsNotCalledForScale(t *testing.T) {
	t.Parallel()

	var mutateCalls atomic.Int64
	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			mutateCalls.Add(1)
			return &proto.MutateResponse{}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{
		Operation:   admission.OperationScale,
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := report.Err(); err != nil {
		t.Fatalf("the run should have passed: %v", err)
	}
	// A server runs only validators for a scale, so a kit that called Mutate
	// would hold a controller to an answer it is never asked for.
	if calls := mutateCalls.Load(); calls != 0 {
		t.Errorf("the kit called Mutate %d times for a scale", calls)
	}
	res := resultFor(t, report, "mutate_determinism")
	if !res.Skipped || !strings.Contains(res.Reason, "never calls Mutate") {
		t.Errorf("mutate_determinism: skipped=%v reason=%q", res.Skipped, res.Reason)
	}
	for _, name := range []string{"unknown_fields", "concurrency"} {
		if resultFor(t, report, name).Skipped {
			t.Errorf("%s should have run: a server does call Validate for a scale", name)
		}
	}
}

func TestRun_MutatorThatDropsAGroupsUnknownFields(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
			// A controller that decodes a group into its own type and writes
			// it back whole: the fields it knows survive, the fields of a
			// release it was not built against do not. The job's own unknown
			// field is left alone, so checking only the top level misses this.
			var doc map[string]json.RawMessage
			if err := json.Unmarshal(req.GetAdmission().GetJobJson(), &doc); err != nil {
				return nil, err
			}
			var groups []map[string]json.RawMessage
			if err := json.Unmarshal(doc["TaskGroups"], &groups); err != nil {
				return nil, err
			}
			delete(groups[0], unknownField)
			value, err := json.Marshal(groups[0])
			if err != nil {
				return nil, err
			}
			return &proto.MutateResponse{
				Patch: []byte(`[{"op":"replace","path":"/TaskGroups/0","value":` + string(value) + `}]`),
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{Concurrency: 2})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := resultFor(t, report, "unknown_fields")
	if res.Err == nil {
		t.Fatal("re-encoding a group without its unknown field should fail")
	}
	if !strings.Contains(res.Err.Error(), "group 0") {
		t.Fatalf("the unknown field check failed with %v", res.Err)
	}
}

func TestRun_MutatorThatChangesAnUnknownField(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			// The key is still there, with a value of the controller's own
			// choosing. A check that looked only for the key would pass this.
			return &proto.MutateResponse{
				Patch: []byte(`[{"op":"replace","path":"/` + unknownField + `","value":"rewritten"}]`),
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{Concurrency: 2})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := resultFor(t, report, "unknown_fields")
	if res.Err == nil {
		t.Fatal("changing the value of an unknown field should fail")
	}
	if !strings.Contains(res.Err.Error(), "the job") {
		t.Fatalf("the unknown field check failed with %v", res.Err)
	}
}

func TestRun_ControllerThatKeepsStateBetweenCalls(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var lastJobID string

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
			var doc struct {
				ID   string
				Meta map[string]string
			}
			if err := json.Unmarshal(req.GetAdmission().GetJobJson(), &doc); err != nil {
				return nil, err
			}
			if _, set := doc.Meta["job"]; set {
				return &proto.MutateResponse{}, nil
			}

			// The mistake this check exists for: the job is kept in a field
			// and read back rather than carried through the call. A call on
			// its own reads its own job; calls that overlap read each other's,
			// and every one of them still succeeds, so collecting errors finds
			// nothing.
			mu.Lock()
			lastJobID = doc.ID
			mu.Unlock()
			time.Sleep(50 * time.Millisecond)
			mu.Lock()
			seen := lastJobID
			mu.Unlock()

			return &proto.MutateResponse{
				Patch: []byte(`[{"op":"add","path":"/Meta","value":{"job":"` + seen + `"}}]`),
			}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{Concurrency: 4})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := resultFor(t, report, "concurrency")
	if res.Err == nil {
		t.Fatal("a controller that answers from shared state should fail the concurrency check")
	}
	if !strings.Contains(res.Err.Error(), "keeps state between calls") {
		t.Fatalf("the concurrency check failed with %v", res.Err)
	}
}

func TestRun_ControllerThatNeverAnswers(t *testing.T) {
	t.Parallel()

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(ctx context.Context, _ *proto.MutateRequest) (*proto.MutateResponse, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})

	// Without a call timeout this would hang until the test binary's own
	// deadline, which tells the author nothing about which call hung.
	report, err := Run(context.Background(), client, Options{
		CallTimeout: 100 * time.Millisecond,
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if resultFor(t, report, "mutate_determinism").Err == nil {
		t.Fatal("a controller that never answers should fail the determinism check")
	}
}

func TestRun_EveryCallCarriesItsOwnRequestID(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	seen := map[string]int{}
	record := func(id string) {
		mu.Lock()
		defer mu.Unlock()
		seen[id]++
	}

	client := testClient(t, &admission.MockController{
		DescribeFunc: describing(),
		MutateFunc: func(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
			record(req.GetAdmission().GetRequestId())
			return &proto.MutateResponse{}, nil
		},
		ValidateFunc: func(_ context.Context, req *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			record(req.GetAdmission().GetRequestId())
			return &proto.ValidateResponse{}, nil
		},
	})

	report, err := Run(context.Background(), client, Options{Concurrency: 2})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := report.Err(); err != nil {
		t.Fatalf("the run should have passed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 2 {
		t.Fatalf("the kit sent %d distinct request IDs", len(seen))
	}
	// The protocol says the ID is unique per admission, and a controller may
	// key a record or a cache on it.
	for id, calls := range seen {
		if calls != 1 {
			t.Errorf("request ID %q was sent %d times", id, calls)
		}
		if !strings.HasPrefix(id, "conformance-") {
			t.Errorf("request ID %q does not name the kit", id)
		}
	}
}
