// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Version Gate
//
// Project: Wander
//
// Holds named workload identities back until every server of the region runs
// a Wander version that can sign and renew them, and Consul identities until
// every server keeps the job fields that ask for them. A server that does not
// know the renewal Raft command would stop when it applied one, and one that
// does not know a field drops it from its copy of the job.
// -------------------------------------------------------------------------------

package nomad

import (
	"errors"
	"fmt"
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

// ErrWorkloadIdentityVersion is returned while a server of the region cannot
// handle named workload identities yet.
var ErrWorkloadIdentityVersion = errors.New("named workload identities refused")

// ErrConsulIdentityVersion is returned while a server of the region cannot
// keep Consul identities yet.
var ErrConsulIdentityVersion = errors.New("workload identities for Consul refused")

// -------------------------------------------------------------------------
// GATE
// -------------------------------------------------------------------------

// checkWorkloadIdentityVersion returns ErrWorkloadIdentityVersion, naming the
// region and version, unless every server advertises Wander 0.2.0 or later.
func (s *Server) checkWorkloadIdentityVersion() error {
	return s.checkIdentityVersion(ErrWorkloadIdentityVersion, minWanderVersionWorkloadIdentity)
}

// checkIdentityVersion returns refused, naming the region and minimum, unless
// every server of the region advertises minimum or later.
func (s *Server) checkIdentityVersion(refused error, minimum *version.Version) error {
	if !ServersMeetMinimumWanderVersion(s.serf.Members(), s.Region(), minimum) {
		return fmt.Errorf("%w: all servers in region %q must be running Wander %s or later",
			refused, s.Region(), minimum)
	}
	return nil
}

// -------------------------------------------------------------------------
// ADMISSION
// -------------------------------------------------------------------------

// jobWorkloadIdentityVersionHook refuses jobs that use named or Consul
// identities while their gate is closed. Jobs with only the default identity
// always pass.
type jobWorkloadIdentityVersionHook struct {
	srv *Server
}

// Name returns the admission controller name used in errors and logs. It names
// the version gate for named workload identities.
func (jobWorkloadIdentityVersionHook) Name() string {
	return "workload-identity-version"
}

// Validate refuses the job when a group uses Consul identities and a server is
// older than 0.3.0, or has a named identity and a server is too old to sign and
// renew it. It runs after the mutators inject identities.
func (h jobWorkloadIdentityVersionHook) Validate(job *structs.Job) ([]error, error) {
	if slices.ContainsFunc(job.TaskGroups, usesConsulIdentities) {
		return nil, h.srv.checkIdentityVersion(ErrConsulIdentityVersion, minWanderVersionConsulIdentity)
	}
	for _, tg := range job.TaskGroups {
		if len(tg.NamedIdentities()) > 0 {
			return nil, h.srv.checkWorkloadIdentityVersion()
		}
	}
	return nil, nil
}

// usesConsulIdentities reports whether a group holds anything for Consul logins
// that servers older than 0.3.0 drop or ignore: a task consul block, a service
// identity, or a task's consul_default identity.
func usesConsulIdentities(tg *structs.TaskGroup) bool {
	for _, service := range tg.AllServices() {
		if service.Identity != nil {
			return true
		}
	}
	for _, task := range tg.Tasks {
		if task != nil && (task.Consul != nil || task.GetIdentity(structs.ConsulTaskIdentityName) != nil) {
			return true
		}
	}
	return false
}
