// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"errors"
	"fmt"

	"github.com/dustin/go-humanize"
	"github.com/hashicorp/go-multierror"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/admission"
	"github.com/open-wander/wander/nomad/structs"
)

const (
	attrVaultVersion      = `${attr.vault.version}`
	attrConsulVersion     = `${attr.consul.version}`
	attrNomadVersion      = `${attr.nomad.version}`
	attrNomadServiceDisco = `${attr.nomad.service_discovery}`
	attrProviderVersion   = `${attr.plugins.secrets.%s.version}` // takes the provider name
)

var (
	// vaultConstraint is the implicit constraint added to jobs requesting a
	// Vault token
	vaultConstraint = &structs.Constraint{
		LTarget: attrVaultVersion,
		RTarget: ">= 0.6.1",
		Operand: structs.ConstraintSemver,
	}

	// consulServiceDiscoveryConstraint is the implicit constraint added to
	// task groups which include services utilising the Consul provider. The
	// Consul version is pinned to a minimum of that which introduced the
	// namespace feature.
	consulServiceDiscoveryConstraint = &structs.Constraint{
		LTarget: attrConsulVersion,
		RTarget: ">= 1.7.0",
		Operand: structs.ConstraintSemver,
	}

	// nativeServiceDiscoveryConstraint is the constraint injected into task
	// groups that utilise Nomad's native service discovery feature. This is
	// needed, as operators can disable the client functionality, and therefore
	// we need to ensure task groups are placed where they can run
	// successfully.
	nativeServiceDiscoveryConstraint = &structs.Constraint{
		LTarget: attrNomadServiceDisco,
		RTarget: "true",
		Operand: "=",
	}

	// nativeServiceDiscoveryChecksConstraint is the constraint injected into task
	// groups that utilize Nomad's native service discovery checks feature. This
	// is needed, as operators can have versions of Nomad pre-v1.4 mixed into a
	// cluster with v1.4 servers, causing jobs to be placed on incompatible
	// clients.
	nativeServiceDiscoveryChecksConstraint = &structs.Constraint{
		LTarget: attrNomadVersion,
		RTarget: ">= 1.4.0",
		Operand: structs.ConstraintSemver,
	}
)

type admissionController interface {
	Name() string
}

// jobMutator and jobValidator are the two halves of job admission. Both are
// given the request the job is being admitted for; the built-in hooks ignore
// it, but an external controller cannot decide anything sound about a job
// without knowing who asked and what for.
type jobMutator interface {
	admissionController
	Mutate(*admission.RequestContext, *structs.Job) (out *structs.Job, warnings []error, err error)
}

type jobValidator interface {
	admissionController
	Validate(*admission.RequestContext, *structs.Job) (warnings []error, err error)
}

func (j *Job) admissionControllers(rctx *admission.RequestContext, job *structs.Job) (out *structs.Job, warnings []error, err error) {
	// Mutators run first before validators, so validators view the final rendered job.
	// So, mutators must handle invalid jobs.
	out, warnings, err = j.admissionMutators(rctx, job)
	if err != nil {
		return nil, nil, err
	}

	validateWarnings, err := j.admissionValidators(rctx, out)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, validateWarnings...)

	return out, warnings, nil
}

// admissionMutator returns an updated job as well as warnings or an error.
func (j *Job) admissionMutators(rctx *admission.RequestContext, job *structs.Job) (_ *structs.Job, warnings []error, err error) {
	var w []error
	for _, mutator := range j.mutators {
		job, w, err = mutator.Mutate(rctx, job)
		j.logger.Trace("job mutate results", "mutator", mutator.Name(), "warnings", w, "error", err)
		if err != nil {
			// An admission error already says which controller refused and
			// why; wrapping it would bury that under a second sentence and
			// would hide the status code the caller should see.
			var admissionErr *admission.Error
			if errors.As(err, &admissionErr) {
				return nil, nil, err
			}
			return nil, nil, fmt.Errorf("error in job mutator %s: %v", mutator.Name(), err)
		}
		warnings = append(warnings, w...)
	}
	return job, warnings, err
}

// admissionValidators returns a slice of validation warnings and a multierror
// of validation failures.
func (j *Job) admissionValidators(rctx *admission.RequestContext, origJob *structs.Job) ([]error, error) {
	// ensure job is not mutated
	job := origJob.Copy()

	var warnings []error
	var errs error

	for _, validator := range j.validators {
		w, err := validator.Validate(rctx, job)
		j.logger.Trace("job validate results", "validator", validator.Name(), "warnings", w, "error", err)
		if err != nil {
			errs = multierror.Append(errs, err)
		}
		warnings = append(warnings, w...)
	}

	if errs != nil {
		// Wander will not accept this job whatever the operator's own
		// controllers think of it, so they are not asked. A controller that
		// rejects for its own reasons would otherwise be blamed for a job that
		// was invalid to begin with.
		return warnings, errs
	}

	// The operator's own controllers have the last word, and see the job as
	// every built-in mutator left it.
	if j.external.Enabled() {
		w, err := j.external.Validate(rctx, job)
		warnings = append(warnings, w...)
		if err != nil {
			return warnings, err
		}
	}

	return warnings, nil
}

// admissionError turns a refusal by admission control into an answer with the
// right status on it: a job the rules say no to is the caller's to fix, while a
// controller that could not be asked is the operator's.
//
// The refusal is logged and counted here and nowhere else. It is never written
// to Raft: a job that was not admitted has no version for a record to belong
// to, and a refusal that a caller can provoke at will must not be able to grow
// the Raft log.
func (j *Job) admissionError(rctx *admission.RequestContext, err error) error {
	var admissionErr *admission.Error
	if !errors.As(err, &admissionErr) {
		return err
	}

	// Codes only. A controller writes its message for whoever submitted the
	// job and may quote a field of it, which the server log is the wrong place
	// for.
	fields := []any{
		"request_id", rctx.GetRequestID(),
		"operation", rctx.GetOperation(),
		"namespace", rctx.GetNamespace(),
		"controllers", admissionErr.Controllers(),
		"codes", admissionErr.Codes(),
	}
	if rctx.IsDryRun() {
		// A plan or a validate asked what would happen and was told. Nothing
		// was refused that an operator needs to know about.
		j.logger.Debug("admission controllers would refuse this job", fields...)
	} else {
		j.logger.Info("admission controllers refused a job", fields...)
	}

	return structs.NewErrRPCCoded(admissionErr.StatusCode(), admissionErr.Error())
}

// recordAdmission attaches the audit record of this admission to the register
// request that is about to be written. Nothing is attached when no controller
// was asked, so a cluster with none configured writes exactly what it wrote
// before.
func (j *Job) recordAdmission(rctx *admission.RequestContext, req *structs.JobRegisterRequest) {
	record := rctx.Record(j.srv.Admission().PublishedFingerprint(), req.Job.ID)
	if record == nil {
		return
	}

	if !j.srv.canRecordAdmission() {
		// The controllers still ran and the job is still admitted; only the
		// record waits for the region to finish upgrading. Logged rather than
		// dropped silently, because an operator auditing a job version will
		// otherwise find nothing and have no way to know why.
		j.logger.Warn("not recording what the admission controllers did: a server of the region is older",
			append(admissionLogFields(rctx, record, req.Job.ID),
				"minimum_version", minWanderVersionAdmissionRecord.String())...)
		return
	}

	req.Admission = record

	// What the controllers did is logged by the server that handled the write,
	// so that an operator has it even when nothing is reading the event stream
	// and after the record has been evicted with its job version.
	j.logger.Info("admission controllers admitted a job", admissionLogFields(rctx, record, req.Job.ID)...)
}

// logUnchangedAdmission is the line an admission leaves when the submission it
// was for turned out to change nothing. There is no new job version for a
// record to belong to, so nothing is written to Raft and nothing is streamed,
// and the log is the only place the admission appears at all.
func (j *Job) logUnchangedAdmission(rctx *admission.RequestContext, jobID string) {
	record := rctx.Record(j.srv.Admission().PublishedFingerprint(), jobID)
	if record == nil {
		return
	}
	j.logger.Info("admission controllers ran on a re-submission that changed nothing",
		admissionLogFields(rctx, record, jobID)...)
}

// logDryRunAdmission is the line a plan or a validate leaves. A dry run writes
// no job version, so it writes no record either, and it is answering a question
// rather than reporting a decision: debug rather than info.
func (j *Job) logDryRunAdmission(rctx *admission.RequestContext, jobID string) {
	record := rctx.Record(j.srv.Admission().PublishedFingerprint(), jobID)
	if record == nil {
		return
	}
	j.logger.Debug("admission controllers were asked about a job that was not written",
		admissionLogFields(rctx, record, jobID)...)
}

// admissionLogFields describes one admission for the log: who ran, what each of
// them decided, how much they changed and the codes of anything they refused.
// Never a value, a patch or a message: a controller writes its message for
// whoever submitted the job and may quote a field of it.
func admissionLogFields(rctx *admission.RequestContext, record *structs.JobAdmissionRecord, jobID string) []any {
	results := make([]string, 0, len(record.Controllers))
	var changed int
	var codes []string
	for _, c := range record.Controllers {
		results = append(results, c.Name+"="+c.Result)
		changed += len(c.Changes) + c.ChangesDropped
		codes = append(codes, c.Violations...)
	}

	fields := []any{
		"request_id", record.RequestID,
		"job", jobID,
		"namespace", record.Namespace,
		"operation", record.Operation,
		"controllers", results,
		"changed_fields", changed,
	}
	if len(codes) > 0 {
		fields = append(fields, "codes", codes)
	}
	// Which token asked is in the log and not in the record, which is readable
	// with read-job on the namespace. The request ID ties the two together for
	// anyone who may read both.
	if token := rctx.Identity.GetACLToken(); token != nil {
		fields = append(fields, "accessor_id", token.AccessorID)
		if token.Name != "" {
			fields = append(fields, "token_name", token.Name)
		}
	}
	return fields
}

// jobCanonicalizer calls job.Canonicalize (sets defaults and initializes
// fields) and returns any errors as warnings.
type jobCanonicalizer struct {
	srv *Server
}

func (c *jobCanonicalizer) Name() string {
	return "canonicalize"
}

func (c *jobCanonicalizer) Mutate(_ *admission.RequestContext, job *structs.Job) (*structs.Job, []error, error) {
	job.Canonicalize()

	// If the job priority is not set, we fallback on the defaults specified in the server config
	if job.Priority == 0 {
		job.Priority = c.srv.GetConfig().JobDefaultPriority
	}

	return job, nil, nil
}

// jobImpliedConstraints adds constraints to a job implied by other job fields
// and blocks.
type jobImpliedConstraints struct{}

func (jobImpliedConstraints) Name() string {
	return "constraints"
}

func (jobImpliedConstraints) Mutate(_ *admission.RequestContext, j *structs.Job) (*structs.Job, []error, error) {
	// Get the Vault blocks in the job
	vaultBlocks := j.Vault()

	// Get the required signals
	signals := j.RequiredSignals()

	// Identify which task groups are utilising Nomad native service discovery.
	nativeServiceDisco := j.RequiredNativeServiceDiscovery()

	// Identify which task groups are utilising Consul service discovery.
	consulServiceDisco := j.RequiredConsulServiceDiscovery()

	// Iterate through all the task groups within the job and add any required
	// constraints. When adding new implicit constraints, they should go inside
	// this single loop, with a new constraintMatcher if needed.
	for _, tg := range j.TaskGroups {

		// If the task group utilises Vault, run the mutator.
		if _, ok := vaultBlocks[tg.Name]; ok {
			mutateConstraint(constraintMatcherLeft, tg, vaultConstraint)
		}

		// Check whether the task group is using signals. In the case that it
		// is, we flatten the signals and build a constraint, then run the
		// mutator.
		if tgSignals, ok := signals[tg.Name]; ok {
			required := helper.UniqueMapSliceValues(tgSignals)
			sigConstraint := getSignalConstraint(required)
			mutateConstraint(constraintMatcherFull, tg, sigConstraint)
		}

		// If the task group utilises Nomad service discovery, run the mutator.
		if nativeServiceDisco.Basic.Contains(tg.Name) {
			mutateConstraint(constraintMatcherFull, tg, nativeServiceDiscoveryConstraint)
		}

		// If the task group utilizes NSD checks, run the mutator.
		if nativeServiceDisco.Checks.Contains(tg.Name) {
			mutateConstraint(constraintMatcherFull, tg, nativeServiceDiscoveryChecksConstraint)
		}

		// If the task group utilises Consul service discovery, run the mutator.
		if ok := consulServiceDisco[tg.Name]; ok {
			mutateConstraint(constraintMatcherLeft, tg, consulServiceDiscoveryConstraint)
		}

		// Place the group only on clients with every secrets provider it uses.
		for _, provider := range tg.SecretProviders() {
			mutateConstraint(constraintMatcherLeft, tg, &structs.Constraint{
				LTarget: fmt.Sprintf(attrProviderVersion, provider),
				Operand: structs.ConstraintAttributeIsSet,
			})
		}
	}

	return j, nil, nil
}

// constraintMatcher is a custom type which helps control how constraints are
// identified as being present within a task group.
type constraintMatcher uint

const (
	// constraintMatcherFull ensures that a constraint is only considered found
	// when they match totally. This check is performed using the
	// structs.Constraint Equal function.
	constraintMatcherFull constraintMatcher = iota

	// constraintMatcherLeft ensure that a constraint is considered found if
	// the constraints LTarget is matched only. This allows an existing
	// constraint to override the proposed implicit one.
	constraintMatcherLeft
)

// mutateConstraint is a generic mutator used to set implicit constraints
// within the task group if they are needed.
func mutateConstraint(matcher constraintMatcher, taskGroup *structs.TaskGroup, constraint *structs.Constraint) {

	var found bool

	// It's possible to switch on the matcher within the constraint loop to
	// reduce repetition. This, however, means switching per constraint,
	// therefore we do it here.
	switch matcher {
	case constraintMatcherFull:
		for _, c := range taskGroup.Constraints {
			if c.Equal(constraint) {
				found = true
				break
			}
		}
	case constraintMatcherLeft:
		for _, c := range taskGroup.Constraints {
			if c.LTarget == constraint.LTarget {
				found = true
				break
			}
		}
	}

	// If we didn't find a suitable constraint match, add one.
	if !found {
		taskGroup.Constraints = append(taskGroup.Constraints, constraint)
	}
}

// jobValidate validates a Job and task drivers and returns an error if there is
// a validation problem or if the Job is of a type a user is not allowed to
// submit.
type jobValidate struct {
	srv *Server
}

func (*jobValidate) Name() string {
	return "validate"
}

func (v *jobValidate) Validate(_ *admission.RequestContext, job *structs.Job) (warnings []error, err error) {
	validationErrors := new(multierror.Error)
	if err := job.Validate(); err != nil {
		multierror.Append(validationErrors, err)
	}

	// Get any warnings
	jobWarnings := job.Warnings()
	if jobWarnings != nil {
		if multi, ok := jobWarnings.(*multierror.Error); ok {
			// Unpack multiple warnings
			warnings = append(warnings, multi.Errors...)
		} else {
			warnings = append(warnings, jobWarnings)
		}
	}

	// TODO: Validate the driver configurations. These had to be removed in 0.9
	//       to support driver plugins, but see issue: #XXXX for more info.

	if job.Type == structs.JobTypeCore {
		multierror.Append(validationErrors, fmt.Errorf("job type cannot be core"))
	}

	if len(job.Payload) != 0 {
		multierror.Append(validationErrors, fmt.Errorf("job can't be submitted with a payload, only dispatched"))
	}

	if job.Priority < structs.JobMinPriority || job.Priority > v.srv.config.JobMaxPriority {
		multierror.Append(validationErrors, fmt.Errorf("job priority must be between [%d, %d]", structs.JobMinPriority, v.srv.config.JobMaxPriority))
	}

	return warnings, validationErrors.ErrorOrNil()
}

type memoryOversubscriptionValidate struct {
	srv *Server
}

func (*memoryOversubscriptionValidate) Name() string {
	return "memory_oversubscription"
}

func (v *memoryOversubscriptionValidate) Validate(_ *admission.RequestContext, job *structs.Job) (warnings []error, err error) {
	_, c, err := v.srv.State().SchedulerConfig()
	if err != nil {
		return nil, err
	}

	pool, err := v.srv.State().NodePoolByName(nil, job.NodePool)
	if err != nil {
		return nil, err
	}

	if pool.MemoryOversubscriptionEnabled(c) {
		return nil, nil
	}

	for _, tg := range job.TaskGroups {
		for _, t := range tg.Tasks {
			if t.Resources != nil && t.Resources.MemoryMaxMB != 0 {
				warnings = append(warnings, fmt.Errorf("Memory oversubscription is not enabled; Task \"%v.%v\" memory_max value will be ignored. Update the Scheduler Configuration to allow oversubscription.", tg.Name, t.Name))
			}
		}
	}

	return warnings, err
}

// submissionController is used to protect against job source sizes that exceed
// the maximum as set in server config as job_max_source_size
//
// Such jobs will have their source discarded and emit a warning, but the job
// itself will still continue with being registered.
func (j *Job) submissionController(args *structs.JobRegisterRequest) error {
	if args.Submission == nil {
		return nil
	}
	maxSize := j.srv.GetConfig().JobMaxSourceSize
	submission := args.Submission
	// discard the submission if the source + variables is larger than the maximum
	// allowable size as set by client config
	totalSize := len(submission.Source)
	totalSize += len(submission.Variables)
	for key, value := range submission.VariableFlags {
		totalSize += len(key)
		totalSize += len(value)
	}
	if totalSize > maxSize {
		args.Submission = nil
		totalSizeHuman := humanize.Bytes(uint64(totalSize))
		maxSizeHuman := humanize.Bytes(uint64(maxSize)) // #nosec G115 -- size is only formatted for an error message and is a non-negative configured limit
		return fmt.Errorf("job source size of %s exceeds maximum of %s and will be discarded", totalSizeHuman, maxSizeHuman)
	}
	return nil
}

// requestContext describes the request a job is being admitted for. The
// operation is this endpoint's own: it is never read from a field of the
// request, because a caller could then claim an operation the configured
// controllers stay out of.
func (j *Job) requestContext(args structs.RequestWithIdentity, operation string, policyOverride, dryRun bool) (*admission.RequestContext, error) {
	namespace := ""
	if ns, ok := args.(interface{ RequestNamespace() string }); ok {
		namespace = ns.RequestNamespace()
	}
	rctx := &admission.RequestContext{
		RequestID:      uuid.Generate(),
		Operation:      operation,
		Namespace:      namespace,
		Region:         j.srv.Region(),
		DryRun:         dryRun,
		PolicyOverride: policyOverride,
		Identity:       args.GetIdentity(),
		ACLsDisabled:   !j.srv.GetConfig().ACLEnabled,
	}

	// What a workload identity may do is in the policies attached to its job,
	// which a controller has to be told along with who the caller is. Reading
	// them costs a state read, so it only happens when there is somebody to
	// tell. A workload whose policies cannot be resolved is not described as
	// holding none: the request fails instead.
	if claims := rctx.Identity.GetClaims(); claims != nil && j.external.Enabled() {
		policies, err := j.srv.resolvePoliciesForClaims(claims)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(policies))
		for _, policy := range policies {
			names = append(names, policy.Name)
		}
		rctx.IdentityPolicies = names
	}

	return rctx, nil
}

// preserveTaskGroupCounts copies the counts of the stored job onto the
// submitted one, for a caller that asked not to undo a scaling action with a
// job file that does not know about it.
func preserveTaskGroupCounts(existing, job *structs.Job) {
	prevCounts := make(map[string]int, len(existing.TaskGroups))
	for _, tg := range existing.TaskGroups {
		prevCounts[tg.Name] = tg.Count
	}
	for _, tg := range job.TaskGroups {
		if count, ok := prevCounts[tg.Name]; ok {
			tg.Count = count
		}
	}
}

// jobModifyIndexOf is the stored job's modify index, and zero when there is no
// stored job. A job that did not exist and one at index zero cannot be
// confused: the first write of a job is at a non-zero Raft index.
func jobModifyIndexOf(job *structs.Job) uint64 {
	if job == nil {
		return 0
	}
	return job.JobModifyIndex
}
