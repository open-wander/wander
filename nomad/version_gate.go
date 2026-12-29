// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Job Version Gates
//
// Project: Wander
//
// Holds back what older servers cannot handle until every server of the region
// runs a Wander version that can: named workload identities, which need the
// renewal Raft command, and sticky volumes, the job ui block, Consul identities,
// task secrets, template once and run_on_first_render, and service kinds, which
// are job fields. A server that does not know a Raft command would stop when it
// applied one, and one that does not know a field drops it from its copy of the
// job.
// -------------------------------------------------------------------------------

package nomad

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/hashicorp/go-version"
	"github.com/open-wander/wander/nomad/structs"
)

// -------------------------------------------------------------------------
// VARIABLES
// -------------------------------------------------------------------------

// minWanderVersionWorkloadIdentity is the first Wander version that knows named
// workload identities and the Raft command that stores their renewals.
var minWanderVersionWorkloadIdentity = version.Must(version.NewVersion("0.2.0"))

// minWanderVersionConsulIdentity is the first Wander version that keeps task
// consul blocks, service identities and service tokens.
var minWanderVersionConsulIdentity = version.Must(version.NewVersion("0.3.0"))

// minWanderVersionSecrets is the first Wander version that keeps task secrets.
var minWanderVersionSecrets = version.Must(version.NewVersion("0.3.0"))

// minWanderVersionTemplateOnce is the first Wander version that keeps template
// once and change script run_on_first_render.
var minWanderVersionTemplateOnce = version.Must(version.NewVersion("0.3.0"))

// minWanderVersionServiceKind is the first Wander version that keeps a
// service's kind.
var minWanderVersionServiceKind = version.Must(version.NewVersion("0.3.0"))

// minWanderVersionDrainAccessor is the first Wander version that a drain update
// may be written for with an accessor ID in place of the caller's token. The
// field is read from 0.3.0, but the gate ignores prerelease suffixes, so a 0.3.0
// gate would also pass earlier 0.3.0-dev builds, which drop the field and would
// record a blank accessor. Writing therefore starts once every server runs 0.3.1
// or later.
var minWanderVersionDrainAccessor = version.Must(version.NewVersion("0.3.1"))

// minWanderVersionSidecarIdentity is the first Wander version that keeps the
// identities of a sidecar_task block.
var minWanderVersionSidecarIdentity = version.Must(version.NewVersion("0.4.0"))

// minWanderVersionMaxRunDuration is the first Wander version that keeps a
// group's max_run_duration.
var minWanderVersionMaxRunDuration = version.Must(version.NewVersion("0.4.0"))

// minWanderVersionDispatchPriority is the first Wander version that reads the
// priority of a dispatch.
var minWanderVersionDispatchPriority = version.Must(version.NewVersion("0.4.0"))

// minWanderVersionNodeMaxAllocs is the first Wander version that keeps a node's
// limit on allocations.
var minWanderVersionNodeMaxAllocs = version.Must(version.NewVersion("0.4.0"))

// minWanderVersionAdmissionRecord is the first Wander version that knows the
// audit record of the external admission controllers. A server that does not
// know the field drops it when it applies the registration, so the record would
// exist on some servers of the region and not on others. It names the release
// this landed in, as the gates of that release above do.
//
// Unlike the gates above, this one refuses nothing: the controllers still run
// and the job is still admitted, only the record is held back.
var minWanderVersionAdmissionRecord = version.Must(version.NewVersion("0.4.0"))

// ErrWorkloadIdentityVersion is returned while a server of the region cannot
// handle named workload identities yet.
var ErrWorkloadIdentityVersion = errors.New("named workload identities refused")

// ErrConsulIdentityVersion is returned while a server of the region cannot
// keep Consul identities yet.
var ErrConsulIdentityVersion = errors.New("workload identities for Consul refused")

// ErrSidecarIdentityVersion is returned while a server of the region cannot
// keep the identities of a sidecar_task block yet.
var ErrSidecarIdentityVersion = errors.New("sidecar_task identities refused")

// ErrMaxRunDurationVersion is returned while a server of the region cannot keep
// a group's max_run_duration yet.
var ErrMaxRunDurationVersion = errors.New("max_run_duration refused")

// ErrDispatchPriorityVersion is returned while a server of the region ignores the
// priority of a dispatch.
var ErrDispatchPriorityVersion = errors.New("dispatch priority refused")

// ErrSecretsVersion is returned while a server of the region cannot keep task
// secrets yet.
var ErrSecretsVersion = errors.New("job secrets refused")

// ErrTemplateOnceVersion is returned while a server of the region cannot keep
// template once and change script run_on_first_render yet.
var ErrTemplateOnceVersion = errors.New("template once and run_on_first_render refused")

// ErrServiceKindVersion is returned while a server of the region cannot keep a
// service's kind yet.
var ErrServiceKindVersion = errors.New("service kind refused")

// ErrStickyVolumesVersion is returned while a server of the region cannot keep
// the sticky field of a volume request yet.
var ErrStickyVolumesVersion = errors.New("sticky volumes refused")

// ErrJobUIVersion is returned while a server of the region cannot keep the job
// ui block yet.
var ErrJobUIVersion = errors.New("job ui block refused")

// versionGate refuses a job with refused while it uses something that a server
// older than minimum drops or cannot handle.
type versionGate struct {
	uses    func(*structs.Job) bool
	refused error
	minimum *version.Version
}

// versionGates are checked in order, highest minimum first, so a job that uses
// several gated things is refused with the version it needs.
var versionGates = []versionGate{
	{anyGroup(anyService(usesSidecarIdentities)), ErrSidecarIdentityVersion, minWanderVersionSidecarIdentity},
	{anyGroup(usesMaxRunDuration), ErrMaxRunDurationVersion, minWanderVersionMaxRunDuration},
	{anyGroup(usesConsulIdentities), ErrConsulIdentityVersion, minWanderVersionConsulIdentity},
	{anyGroup(usesSecrets), ErrSecretsVersion, minWanderVersionSecrets},
	{anyGroup(usesTemplateOnce), ErrTemplateOnceVersion, minWanderVersionTemplateOnce},
	{anyGroup(anyService(usesServiceKind)), ErrServiceKindVersion, minWanderVersionServiceKind},
	{jobUsesUI, ErrJobUIVersion, minWanderVersionJobUI},
	{anyGroup(usesNamedIdentities), ErrWorkloadIdentityVersion, minWanderVersionWorkloadIdentity},
	{jobUsesStickyVolumes, ErrStickyVolumesVersion, minWanderVersionDynamicHostVolumes},
}

// -------------------------------------------------------------------------
// GATE
// -------------------------------------------------------------------------

// checkWorkloadIdentityVersion returns ErrWorkloadIdentityVersion, naming the
// region and version, unless every server advertises Wander 0.2.0 or later.
func (s *Server) checkWorkloadIdentityVersion() error {
	return s.checkMinimumVersion(ErrWorkloadIdentityVersion, minWanderVersionWorkloadIdentity)
}

// canRecordAdmission reports whether every server of the region keeps the audit
// record of the external admission controllers.
func (s *Server) canRecordAdmission() bool {
	return ServersMeetMinimumWanderVersion(
		s.serf.Members(), s.Region(), minWanderVersionAdmissionRecord)
}

// checkMinimumVersion returns refused, naming the region and minimum, unless
// every server of the region advertises minimum or later.
func (s *Server) checkMinimumVersion(refused error, minimum *version.Version) error {
	if !ServersMeetMinimumWanderVersion(s.serf.Members(), s.Region(), minimum) {
		return fmt.Errorf("%w: all servers in region %q must be running Wander %s or later",
			refused, s.Region(), minimum)
	}
	return nil
}

// checkJobVersion returns the error of the first gate the job uses while a
// server of the region is older than its minimum. Job validation reports it
// as a validation error.
func (s *Server) checkJobVersion(job *structs.Job) error {
	for _, g := range versionGates {
		if g.uses(job) {
			if err := s.checkMinimumVersion(g.refused, g.minimum); err != nil {
				return err
			}
		}
	}
	return nil
}

// refuseJobVersion is checkJobVersion as an RPC error with status 503, which
// tells the caller to retry once the region is upgraded. Register, plan,
// scaling and dispatch check it before they write or plan the job.
func (s *Server) refuseJobVersion(job *structs.Job) error {
	if err := s.checkJobVersion(job); err != nil {
		return structs.NewErrRPCCoded(http.StatusServiceUnavailable, err.Error())
	}
	return nil
}

// forwardsToLeader returns whether a request for region goes from this server to
// the leader of its own region. Such a request is checked before it leaves,
// because the leader may be the older server, which drops the fields it does not
// know without an error. On the leader the checks run after authorization and
// validation, whose errors tell the caller more.
func (s *Server) forwardsToLeader(region string) bool {
	isLeader, _ := s.getLeader()
	return !isLeader && region == s.Region()
}

// refuseJobBeforeForward is refuseJobVersion for a server that forwards the job
// to the leader.
func (s *Server) refuseJobBeforeForward(region string, job *structs.Job) error {
	if job == nil || !s.forwardsToLeader(region) {
		return nil
	}
	return s.refuseJobVersion(job)
}

// refuseDispatchPriority returns an RPC error with status 503 while a server of
// the region is too old for the priority of a dispatch.
func (s *Server) refuseDispatchPriority(args *structs.JobDispatchRequest) error {
	if args.Priority == 0 {
		return nil
	}
	if err := s.checkMinimumVersion(ErrDispatchPriorityVersion, minWanderVersionDispatchPriority); err != nil {
		return structs.NewErrRPCCoded(http.StatusServiceUnavailable, err.Error())
	}
	return nil
}

// -------------------------------------------------------------------------
// USES
// -------------------------------------------------------------------------

// anyGroup turns a check of one task group into a check of the whole job, true
// when any group passes it.
func anyGroup(uses func(*structs.TaskGroup) bool) func(*structs.Job) bool {
	return func(job *structs.Job) bool {
		return slices.ContainsFunc(job.TaskGroups, uses)
	}
}

// anyService turns a check of one service into a check of a task group, true
// when any group or task service passes it.
func anyService(uses func(*structs.Service) bool) func(*structs.TaskGroup) bool {
	return func(tg *structs.TaskGroup) bool {
		for _, service := range tg.AllServices() {
			if uses(service) {
				return true
			}
		}
		return false
	}
}

// usesConsulIdentities reports whether a group holds anything for Consul logins
// that servers older than 0.3.0 drop or ignore: a task consul block, a service
// identity, or a task's consul_default identity.
func usesConsulIdentities(tg *structs.TaskGroup) bool {
	hasServiceIdentity := anyService(func(s *structs.Service) bool { return s.Identity != nil })
	if hasServiceIdentity(tg) {
		return true
	}
	for _, task := range tg.Tasks {
		if task != nil && (task.Consul != nil || task.GetIdentity(structs.ConsulTaskIdentityName) != nil) {
			return true
		}
	}
	return false
}

// usesNamedIdentities reports whether a group has a named identity to sign and
// renew, which servers older than 0.2.0 cannot do.
func usesNamedIdentities(tg *structs.TaskGroup) bool {
	return len(tg.NamedIdentities()) > 0
}

// usesSecrets reports whether a group's tasks declare secrets, which servers
// older than 0.3.0 drop from the job.
func usesSecrets(tg *structs.TaskGroup) bool {
	return len(tg.SecretProviders()) > 0
}

// usesTemplateOnce reports whether a group's templates set once or a change
// script's run_on_first_render, which servers older than 0.3.0 drop from the
// job.
func usesTemplateOnce(tg *structs.TaskGroup) bool {
	for _, task := range tg.Tasks {
		if task == nil {
			continue
		}
		for _, tmpl := range task.Templates {
			if tmpl != nil && (tmpl.Once || (tmpl.ChangeScript != nil && tmpl.ChangeScript.RunOnFirstRender)) {
				return true
			}
		}
	}
	return false
}

// usesServiceKind reports whether a service sets a kind, which servers older
// than 0.3.0 drop from the job.
func usesServiceKind(s *structs.Service) bool {
	return s.Kind != ""
}

// usesSidecarIdentities reports whether a service's sidecar_task block has
// identities, which servers older than 0.4.0 drop from the job.
func usesSidecarIdentities(s *structs.Service) bool {
	if s.Connect == nil || s.Connect.SidecarTask == nil {
		return false
	}
	st := s.Connect.SidecarTask
	return st.Identity != nil || len(st.Identities) > 0
}

// usesMaxRunDuration reports whether a group sets max_run_duration, which
// servers older than 0.4.0 drop from the job.
func usesMaxRunDuration(tg *structs.TaskGroup) bool {
	return tg.MaxRunDuration != nil
}
