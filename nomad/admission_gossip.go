// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Configuration Consistency
//
// Project: Wander
//
// Every server of a region runs the admission controllers, so a job meets the
// same rules whichever server a submission is forwarded to — but only if every
// server is configured the same way. A server that is not is not an error the
// cluster can resolve on its own: the operator has to. So each one gossips a
// short fingerprint of its admission configuration and says so, naming the
// peer, when a peer's differs.
// -------------------------------------------------------------------------------

package nomad

import (
	"maps"

	"github.com/hashicorp/serf/serf"
)

// wanderAdmissionTag carries the first characters of a server's admission
// configuration fingerprint. A server with no controller configured carries no
// tag at all, so that an operator reading the gossip can tell "none
// configured" from "configured differently".
const wanderAdmissionTag = "wander_admission"

// setAdmissionGossipTag publishes what this server's admission configuration
// now is, keeping every other tag as it was. Serf replaces the whole tag set,
// so the current set is read and amended rather than rebuilt.
func (s *Server) setAdmissionGossipTag() error {
	if s.serf == nil {
		return nil
	}

	tags := maps.Clone(s.serf.LocalMember().Tags)
	if tags == nil {
		tags = map[string]string{}
	}

	fingerprint := s.admission.GossipFingerprint()
	switch {
	case fingerprint == "":
		if _, ok := tags[wanderAdmissionTag]; !ok {
			return nil
		}
		delete(tags, wanderAdmissionTag)
	case tags[wanderAdmissionTag] == fingerprint:
		return nil
	default:
		tags[wanderAdmissionTag] = fingerprint
	}

	return s.serf.SetTags(tags)
}

// warnAdmissionMismatch logs, naming the peer, when a server of this region is
// not running the admission configuration this one is. It cannot be an error:
// a rolling configuration change goes through this state on purpose, and
// refusing to gossip with a peer would cost the cluster its quorum over a
// disagreement about job policy.
//
// A steady mismatch is logged once per peer and fingerprint rather than on
// every gossip refresh, so that a cluster left half-configured overnight does
// not fill the log.
func (s *Server) warnAdmissionMismatch() {
	if s.serf == nil {
		return
	}

	local := s.serf.LocalMember()
	mine := local.Tags[wanderAdmissionTag]

	s.admissionWarnLock.Lock()
	defer s.admissionWarnLock.Unlock()

	present := make(map[string]struct{})
	for _, member := range s.serf.Members() {
		if member.Name == local.Name {
			continue
		}
		if member.Tags["role"] != "nomad" || member.Tags["region"] != s.Region() {
			continue
		}
		// A server that has left or been reaped is no longer answering
		// submissions, so its configuration no longer matters. A failed one
		// still counts: it comes back with whatever it had.
		if member.Status != serf.StatusAlive && member.Status != serf.StatusFailed {
			continue
		}

		present[member.Name] = struct{}{}
		theirs := member.Tags[wanderAdmissionTag]
		if theirs == mine {
			delete(s.admissionWarned, member.Name)
			continue
		}
		if warned, ok := s.admissionWarned[member.Name]; ok && warned == theirs {
			continue
		}

		s.admissionWarned[member.Name] = theirs
		s.logger.Warn("a server of this region runs a different admission controller configuration; which rules a job meets then depends on which server answers the submission",
			"peer", member.Name,
			"peer_admission", describeAdmissionTag(theirs),
			"admission", describeAdmissionTag(mine))
	}

	// Forget peers that are gone, so that one which rejoins still
	// mismatched is reported again.
	for name := range s.admissionWarned {
		if _, ok := present[name]; !ok {
			delete(s.admissionWarned, name)
		}
	}
}

// describeAdmissionTag is how a fingerprint reads in a log line. An absent tag
// means no controller is configured, which is the difference an operator most
// needs to see.
func describeAdmissionTag(tag string) string {
	if tag == "" {
		return "none configured"
	}
	return tag
}
