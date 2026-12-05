// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Version Gate
//
// Project: Wander
//
// Holds named workload identities back until every server of the region runs
// a Wander version that can sign and renew them. A server that does not know
// the renewal Raft command would stop when it applied one.
// -------------------------------------------------------------------------------

package nomad

import (
	"errors"
	"fmt"

	"github.com/hashicorp/go-version"
	"github.com/open-wander/wander/nomad/structs"
)

// -------------------------------------------------------------------------
// VARIABLES
// -------------------------------------------------------------------------

// minWanderVersionWorkloadIdentity is the first Wander version that knows named
// workload identities and the Raft command that stores their renewals.
var minWanderVersionWorkloadIdentity = version.Must(version.NewVersion("0.2.0"))

// ErrWorkloadIdentityVersion is returned while a server of the region cannot
// handle named workload identities yet.
var ErrWorkloadIdentityVersion = errors.New("named workload identities refused")

// -------------------------------------------------------------------------
// GATE
// -------------------------------------------------------------------------

// checkWorkloadIdentityVersion returns ErrWorkloadIdentityVersion, naming the
// region and version, unless every server advertises Wander 0.2.0 or later.
func (s *Server) checkWorkloadIdentityVersion() error {
	if !ServersMeetMinimumWanderVersion(s.serf.Members(), s.Region(), minWanderVersionWorkloadIdentity) {
		return fmt.Errorf("%w: all servers in region %q must be running Wander %s or later",
			ErrWorkloadIdentityVersion, s.Region(), minWanderVersionWorkloadIdentity)
	}
	return nil
}

// -------------------------------------------------------------------------
// ADMISSION
// -------------------------------------------------------------------------

// jobWorkloadIdentityVersionHook refuses jobs that use named identities while
// the gate is closed. Jobs with only the default identity always pass.
type jobWorkloadIdentityVersionHook struct {
	srv *Server
}

// Name returns the admission controller name used in errors and logs. It names
// the version gate for named workload identities.
func (jobWorkloadIdentityVersionHook) Name() string {
	return "workload-identity-version"
}

// Validate refuses the job when any task has a named identity and a server of
// the region is too old to sign and renew it.
func (h jobWorkloadIdentityVersionHook) Validate(job *structs.Job) ([]error, error) {
	for _, tg := range job.TaskGroups {
		if tg == nil {
			continue
		}
		for _, task := range tg.Tasks {
			if task != nil && len(task.Identities) > 0 {
				return nil, h.srv.checkWorkloadIdentityVersion()
			}
		}
	}
	return nil, nil
}
