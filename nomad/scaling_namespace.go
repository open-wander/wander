// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Scaling Policy Namespace Repair
//
// Project: Wander
//
// Decides when the state store may file scaling policies under the namespace of
// their job. The Raft command is written at most once, only when a job needs it,
// and only when every server of the region knows it. A cluster without such a
// job never gets the entry, and so can still go back to an older release.
// -------------------------------------------------------------------------------

package nomad

import (
	"fmt"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
)

// minWanderVersionScalingPolicyNamespaces is the first Wander version that knows
// the Raft command that corrects scaling policy namespaces.
var minWanderVersionScalingPolicyNamespaces = version.Must(version.NewVersion("0.3.1"))

// scalingPolicyRepairInterval is how often the leader looks again while a server
// is too old for the repair.
const scalingPolicyRepairInterval = 30 * time.Second

// repairScalingPolicyNamespaces runs on the leader until the repair is in the
// state. While nothing needs it, it keeps looking, because a job can be filed
// wrongly for as long as a server of the region is too old.
func (s *Server) repairScalingPolicyNamespaces(stopCh <-chan struct{}) {
	timer := time.NewTimer(0)
	defer timer.Stop()

	var checked uint64
	for {
		select {
		case <-stopCh:
			return
		case <-timer.C:
		}

		done, err := s.repairScalingPoliciesIfNeeded(&checked)
		if err != nil {
			s.logger.Error("failed to correct scaling policy namespaces", "error", err)
		}
		if done {
			return
		}
		timer.Reset(scalingPolicyRepairInterval)
	}
}

// repairScalingPoliciesIfNeeded returns whether the repair is in the state.
// checked is the index of the jobs that were last found to need none.
func (s *Server) repairScalingPoliciesIfNeeded(checked *uint64) (bool, error) {
	store := s.State()
	if corrected, err := store.ScalingPolicyNamespacesCorrected(); err != nil || corrected {
		return corrected, err
	}
	if !s.canCorrectScalingPolicyNamespaces() {
		return false, nil
	}

	index, err := store.Index("jobs")
	if err != nil || (index != 0 && index == *checked) {
		return false, err
	}
	needed, err := store.NeedsScalingPolicyRepair()
	if err != nil {
		return false, err
	}
	if !needed {
		*checked = index
		return false, nil
	}
	err = s.correctScalingPolicyNamespaces()
	return err == nil, err
}

// canCorrectScalingPolicyNamespaces returns whether every server of the region
// knows the Raft command.
func (s *Server) canCorrectScalingPolicyNamespaces() bool {
	return ServersMeetMinimumWanderVersion(s.serf.Members(), s.Region(), minWanderVersionScalingPolicyNamespaces)
}

// correctScalingPolicyNamespaces writes the repair unless it is already in the
// state. While a server of the region is too old for it, nothing happens and
// policies are filed as in earlier releases.
func (s *Server) correctScalingPolicyNamespaces() error {
	if corrected, err := s.State().ScalingPolicyNamespacesCorrected(); err != nil || corrected {
		return err
	}
	if !s.canCorrectScalingPolicyNamespaces() {
		return nil
	}

	if _, _, err := s.raftApply(structs.ScalingPolicyNamespacesRequestType,
		&structs.ScalingPolicyNamespacesRequest{}); err != nil {
		return fmt.Errorf("correcting scaling policy namespaces: %w", err)
	}
	s.logger.Info("filed scaling policies under the namespaces of their jobs")
	return nil
}

// correctScalingTargets makes a submitted job comparable with the stored one,
// whose targets are corrected once the repair has run.
func correctScalingTargets(snap *state.StateSnapshot, job *structs.Job) error {
	corrected, err := snap.ScalingPolicyNamespacesCorrected()
	if err != nil {
		return err
	}
	if corrected {
		job.CorrectScalingPolicyNamespaces()
	}
	return nil
}
