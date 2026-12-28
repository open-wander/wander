// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Controller Conformance Kit
//
// Project: Wander
//
// Checks an admission controller against the expectations a Wander server has
// of it, so that a controller author finds a fault in their own test suite
// rather than in a cluster. It ships with the protocol module and has no
// dependency on the server.
// -------------------------------------------------------------------------------

// Package conformance checks an admission controller against the
// wander.admission.v1 expectations a Wander server relies on: it answers
// Describe with a protocol version the server speaks, it tolerates fields of
// a job it does not know, it is deterministic, and it survives concurrent
// calls.
//
// The kit calls a controller the way a server does. It sends the job in the
// shape a server sends it, it gives every call a request ID of its own, it
// bounds every call with a timeout, and it leaves out the calls a server would
// not make for the operation under test.
package conformance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
)

// DefaultCallTimeout bounds one call to the controller. It is looser than the
// two seconds a server allows a controller by default, because a test binary
// under the race detector is slower than a server and a kit that failed on
// that would teach its author nothing. A controller author who wants to know
// that the controller answers inside the timeout it is deployed with should
// set Options.CallTimeout to that timeout.
const DefaultCallTimeout = 10 * time.Second

// The names of the checks the kit makes. The three in callChecks are the ones
// that call the controller; describe is made before any of them.
const (
	nameDescribe      = "describe"
	nameDeterminism   = "mutate_determinism"
	nameUnknownFields = "unknown_fields"
	nameConcurrency   = "concurrency"
)

var callChecks = []string{nameDeterminism, nameUnknownFields, nameConcurrency}

// Options configure a conformance run. The zero value is usable: it checks a
// controller with the kit's own small job and the defaults below.
type Options struct {
	// Job is the job the kit sends, as the server sends it. When it is empty
	// the kit uses a small job of its own. A controller whose rules need
	// particular job content should set this to a job those rules apply to, so
	// that the determinism check exercises a real mutation.
	Job []byte

	// Operation is the operation the kit reports. It defaults to
	// "register". The kit skips the Mutate and Validate checks when the
	// controller did not ask for this operation, and skips the Mutate checks
	// for the operations a server never calls Mutate for.
	Operation string

	// Namespace and Region go into the request context, and default to
	// "default" and "global".
	Namespace string
	Region    string

	// Concurrency is how many calls the kit makes at once. Anything below two
	// is raised to the default of 8: one caller says nothing about concurrent
	// calls, and a controller that keeps state between them is exactly what
	// this check is for.
	Concurrency int

	// CallTimeout bounds every call the kit makes, so that a controller that
	// hangs fails a check instead of the whole test binary. It defaults to
	// DefaultCallTimeout.
	CallTimeout time.Duration

	// ServerProtocolVersions are the versions the kit claims to speak, which
	// default to the versions this module defines.
	ServerProtocolVersions []uint32
}

func (o Options) withDefaults() Options {
	if len(o.Job) == 0 {
		o.Job = defaultJob
	}
	if o.Operation == "" {
		o.Operation = admission.OperationRegister
	}
	if o.Namespace == "" {
		o.Namespace = "default"
	}
	if o.Region == "" {
		o.Region = "global"
	}
	if o.Concurrency < 2 {
		o.Concurrency = 8
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = DefaultCallTimeout
	}
	if len(o.ServerProtocolVersions) == 0 {
		o.ServerProtocolVersions = []uint32{admission.ProtocolVersion1}
	}
	return o
}

// Result is one check's outcome. A check the controller's reported roles or
// operations put out of scope is skipped rather than passed, so a run cannot
// look clean because the controller does nothing.
type Result struct {
	Name    string
	Skipped bool
	Reason  string
	Err     error
}

// Report is the outcome of a whole run.
type Report struct {
	// Describe is what the controller reported, and is nil when the Describe
	// check itself failed.
	Describe *proto.DescribeResponse

	Results []Result
}

// Err returns the failures of a run as one error, and nil when every check
// that ran passed and at least one of them called the controller.
func (r *Report) Err() error {
	var errs []error
	for _, res := range r.Results {
		if res.Err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", res.Name, res.Err))
		}
	}
	if err := r.noCallWasMade(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// noCallWasMade reports a run in which every check that calls the controller
// was skipped. Such a run says nothing at all about the controller, and
// returning nil for it would let a controller that asks for no operation, or
// holds no role, pass its author's test suite untouched.
//
// A run whose Describe check failed has no skipped results to report and is
// left to that failure.
func (r *Report) noCallWasMade() error {
	var reasons []string
	for _, name := range callChecks {
		for _, res := range r.Results {
			if res.Name != name {
				continue
			}
			if !res.Skipped {
				return nil
			}
			reasons = append(reasons, fmt.Sprintf("%s (%s)", res.Name, res.Reason))
		}
	}
	if len(reasons) == 0 {
		return nil
	}
	return fmt.Errorf("no check called the controller: %s", strings.Join(reasons, ", "))
}

// run holds what every check needs: the client, the options and the source of
// request IDs.
type run struct {
	client    proto.AdmissionServiceClient
	opts      Options
	requestID func() string
}

// Run checks a controller and returns what it found. It returns an error only
// when a check could not be made at all; a check that failed is in the report.
func Run(ctx context.Context, client proto.AdmissionServiceClient, opts Options) (*Report, error) {
	if client == nil {
		return nil, errors.New("conformance: nil client")
	}
	r := &run{
		client:    client,
		opts:      opts.withDefaults(),
		requestID: requestIDs(),
	}

	report := &Report{}

	desc, err := r.describe(ctx)
	if err != nil {
		report.Results = append(report.Results, Result{Name: nameDescribe, Err: err})
		return report, nil
	}
	report.Describe = desc
	report.Results = append(report.Results, checkTheDescription(desc, r.opts))

	wanted := admission.WantsOperation(desc.GetOperations(), r.opts.Operation)
	callsMutate := admission.OperationCallsMutate(r.opts.Operation)
	mutates := admission.HasRole(desc.GetRoles(), admission.RoleMutate) && callsMutate
	validates := admission.HasRole(desc.GetRoles(), admission.RoleValidate)

	// Why a check is out of scope is worth reporting, because it is as often
	// a mistake in the controller's Describe answer as a deliberate choice.
	var mutateSkip, callSkip string
	switch {
	case !wanted:
		mutateSkip = "the controller did not ask for operation " + r.opts.Operation
		callSkip = mutateSkip
	case !mutates && !validates:
		mutateSkip = "the controller holds no role a server calls for operation " + r.opts.Operation
		callSkip = mutateSkip
	case !callsMutate:
		mutateSkip = "a server never calls Mutate for operation " + r.opts.Operation
	case !mutates:
		mutateSkip = "the controller does not hold the mutate role"
	}

	if mutateSkip != "" {
		report.Results = append(report.Results, skip(nameDeterminism, mutateSkip))
	} else {
		report.Results = append(report.Results, r.checkDeterminism(ctx))
	}

	if callSkip != "" {
		report.Results = append(report.Results,
			skip(nameUnknownFields, callSkip), skip(nameConcurrency, callSkip))
	} else {
		report.Results = append(report.Results, r.checkUnknownFields(ctx, mutates, validates))
		report.Results = append(report.Results, r.checkConcurrency(ctx, mutates, validates))
	}

	return report, nil
}

func skip(name, reason string) Result {
	return Result{Name: name, Skipped: true, Reason: reason}
}

// describe, mutate and validate are the only places the kit calls the
// controller, so that every call carries a request ID of its own and a
// deadline, as a server's calls do.
func (r *run) describe(ctx context.Context) (*proto.DescribeResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.CallTimeout)
	defer cancel()
	return r.client.Describe(ctx, &proto.DescribeRequest{
		ServerProtocolVersions: r.opts.ServerProtocolVersions,
	})
}

func (r *run) mutate(ctx context.Context, job []byte) (*proto.MutateResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.CallTimeout)
	defer cancel()
	return r.client.Mutate(ctx, &proto.MutateRequest{Admission: r.request(job)})
}

func (r *run) validate(ctx context.Context, job []byte) (*proto.ValidateResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.CallTimeout)
	defer cancel()
	return r.client.Validate(ctx, &proto.ValidateRequest{Admission: r.request(job)})
}

// checkTheDescription holds the controller to what a server needs from its
// report: a name, a protocol version in common, at least one known role, and
// only operations and object kinds this version of the protocol defines.
func checkTheDescription(desc *proto.DescribeResponse, opts Options) Result {
	var errs []error
	if desc.GetName() == "" {
		errs = append(errs, errors.New("reported no name"))
	}
	if _, ok := admission.NegotiateProtocolVersion(opts.ServerProtocolVersions, desc.GetProtocolVersions()); !ok {
		errs = append(errs, fmt.Errorf("reported protocol versions %v, none of which the server speaks (%v)",
			desc.GetProtocolVersions(), opts.ServerProtocolVersions))
	}
	var known int
	for _, role := range desc.GetRoles() {
		if admission.HasRole(admission.Roles, role) {
			known++
		}
	}
	if known == 0 {
		errs = append(errs, fmt.Errorf("reported roles %v, none of which this protocol defines (%v)",
			desc.GetRoles(), admission.Roles))
	}
	for _, op := range desc.GetOperations() {
		if !admission.WantsOperation(admission.Operations, op) {
			errs = append(errs, fmt.Errorf("reported unknown operation %q", op))
		}
	}
	for _, kind := range desc.GetObjectKinds() {
		if kind != admission.ObjectKindJob {
			errs = append(errs, fmt.Errorf("reported unknown object kind %q", kind))
		}
	}
	return Result{Name: nameDescribe, Err: errors.Join(errs...)}
}

// checkDeterminism applies the controller's own patch to the job and calls it
// again. A controller that answers the second call with a non-empty patch
// creates a new job version on every run of an unchanged job.
func (r *run) checkDeterminism(ctx context.Context) Result {
	first, err := r.mutate(ctx, r.opts.Job)
	if err != nil {
		return Result{Name: nameDeterminism, Err: fmt.Errorf("first call: %w", err)}
	}
	patched, err := applyPatch(r.opts.Job, first.GetPatch())
	if err != nil {
		return Result{Name: nameDeterminism, Err: fmt.Errorf("applying the first patch: %w", err)}
	}

	second, err := r.mutate(ctx, patched)
	if err != nil {
		return Result{Name: nameDeterminism, Err: fmt.Errorf("second call: %w", err)}
	}
	if !emptyPatch(second.GetPatch()) {
		return Result{Name: nameDeterminism, Err: fmt.Errorf(
			"a second call over the controller's own output returned the patch %s; it must be empty",
			second.GetPatch())}
	}
	return Result{Name: nameDeterminism}
}

// checkUnknownFields sends a job carrying fields no release defines, on the
// job itself, on every group and on every task. A controller must leave them
// alone rather than fail or drop them, because a patch it builds by comparing
// its own input and output never touches fields it does not know.
func (r *run) checkUnknownFields(ctx context.Context, mutates, validates bool) Result {
	job, want, err := withUnknownFields(r.opts.Job)
	if err != nil {
		return Result{Name: nameUnknownFields, Err: err}
	}

	if mutates {
		resp, err := r.mutate(ctx, job)
		if err != nil {
			return Result{Name: nameUnknownFields, Err: fmt.Errorf("mutate: %w", err)}
		}
		patched, err := applyPatch(job, resp.GetPatch())
		if err != nil {
			return Result{Name: nameUnknownFields, Err: fmt.Errorf("applying the patch: %w", err)}
		}
		if err := compareUnknownFields(want, patched); err != nil {
			return Result{Name: nameUnknownFields, Err: err}
		}
	}

	if validates {
		if _, err := r.validate(ctx, job); err != nil {
			return Result{Name: nameUnknownFields, Err: fmt.Errorf("validate: %w", err)}
		}
	}

	return Result{Name: nameUnknownFields}
}

// answer is what the controller made of one job: the job as its patch leaves
// it, and the violation codes it reported.
type answer struct {
	patched  []byte
	verdict  string
	warnings int
}

func (r *run) answer(ctx context.Context, job []byte, mutates, validates bool) (answer, error) {
	a := answer{patched: job}
	if mutates {
		resp, err := r.mutate(ctx, job)
		if err != nil {
			return a, fmt.Errorf("mutate: %w", err)
		}
		patched, err := applyPatch(job, resp.GetPatch())
		if err != nil {
			return a, fmt.Errorf("applying the patch: %w", err)
		}
		a.patched = patched
		a.warnings += len(resp.GetWarnings())
	}
	if validates {
		resp, err := r.validate(ctx, job)
		if err != nil {
			return a, fmt.Errorf("validate: %w", err)
		}
		a.verdict = verdict(resp)
		a.warnings += len(resp.GetWarnings())
	}
	return a, nil
}

// checkConcurrency makes the controller's calls at once and compares each
// answer with the answer to the same job made on its own.
//
// A server calls a controller concurrently, and the mistake this looks for is
// a controller that keeps the job it is working on in a field: its calls
// succeed, so collecting errors finds nothing, but one call answers another
// call's job. The jobs therefore differ from one another, so that an answer
// taken from the wrong one is visible.
func (r *run) checkConcurrency(ctx context.Context, mutates, validates bool) Result {
	jobs, err := jobVariants(r.opts.Job, r.opts.Concurrency)
	if err != nil {
		return Result{Name: nameConcurrency, Err: err}
	}

	alone := make([]answer, len(jobs))
	for i, job := range jobs {
		a, err := r.answer(ctx, job, mutates, validates)
		if err != nil {
			return Result{Name: nameConcurrency, Err: fmt.Errorf("a call made on its own: %w", err)}
		}
		alone[i] = a
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(jobs))
	for i, job := range jobs {
		wg.Add(1)
		go func(i int, job []byte) {
			defer wg.Done()
			together, err := r.answer(ctx, job, mutates, validates)
			if err != nil {
				errCh <- fmt.Errorf("job %d: %w", i, err)
				return
			}
			if mutates && !jsonpatch.Equal(together.patched, alone[i].patched) {
				errCh <- fmt.Errorf(
					"job %d: Mutate called at the same time as the others left a different job from the same call made on its own; the controller keeps state between calls",
					i)
				return
			}
			if validates && together.verdict != alone[i].verdict {
				errCh <- fmt.Errorf(
					"job %d: Validate called at the same time as the others answered %q where the same call made on its own answered %q",
					i, together.verdict, alone[i].verdict)
			}
		}(i, job)
	}

	wg.Wait()
	close(errCh)

	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}
	return Result{Name: nameConcurrency, Err: errors.Join(errs...)}
}

// request builds the request the kit sends. The kit never sets scale or
// dispatch details: a controller that wants those operations is checked
// against them by its own tests, since only it knows what counts are valid.
func (r *run) request(job []byte) *proto.AdmissionRequest {
	return &proto.AdmissionRequest{
		RequestId:  r.requestID(),
		ObjectKind: admission.ObjectKindJob,
		Operation:  r.opts.Operation,
		JobJson:    job,
		Context: &proto.RequestContext{
			Namespace: r.opts.Namespace,
			Region:    r.opts.Region,
			// A server sets dry_run for the operations that write nothing,
			// and a controller may well answer those differently, so the kit
			// sets it where a server would.
			DryRun: r.opts.Operation == admission.OperationPlan ||
				r.opts.Operation == admission.OperationValidate,
			Identity: &proto.RequestContext_AclDisabled{AclDisabled: &proto.AclDisabledIdentity{}},
		},
	}
}

// verdict is a Validate answer reduced to what must not depend on which other
// calls were in flight: the codes it reported, in order. The messages are left
// out because they are written for a person and may quote the job.
func verdict(resp *proto.ValidateResponse) string {
	codes := make([]string, 0, len(resp.GetViolations()))
	for _, violation := range resp.GetViolations() {
		codes = append(codes, violation.GetCode())
	}
	slices.Sort(codes)
	return strings.Join(codes, ",")
}

// requestIDs returns a source of request IDs that are unique per call, as the
// protocol says they are. A controller may key a record or a cache on the ID,
// and a kit that sent the same one every time would make such a controller
// look non-deterministic. The random part keeps two runs against one
// long-lived controller apart; the counter does the work within a run.
func requestIDs() func() string {
	var nonce [6]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		// Only one run against another depends on this, and a controller that
		// cannot be checked because the kit could not find six random bytes
		// would be a poor trade.
		nonce = [6]byte{}
	}
	prefix := hex.EncodeToString(nonce[:])

	var n atomic.Uint64
	return func() string {
		return fmt.Sprintf("conformance-%s-%d", prefix, n.Add(1))
	}
}
