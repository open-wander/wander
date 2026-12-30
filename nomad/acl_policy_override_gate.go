// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"fmt"
	"net/http"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-version"
	"github.com/hashicorp/serf/serf"
	policy "github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/nomad/structs"
)

// minWanderVersionPolicyOverride is the first Wander version that reads the
// policy-override capability name. Older servers refuse to parse a policy that
// spells it, and policies replicate to every region, so the gate covers all
// regions.
var minWanderVersionPolicyOverride = version.Must(version.NewVersion("0.3.0"))

// minWanderVersionOperatorCapabilities is the first Wander version that parses an
// operator block with capabilities and no policy. Older ones refuse it, which
// would break every token that has the policy.
var minWanderVersionOperatorCapabilities = version.Must(version.NewVersion("0.4.0"))

// checkPolicyRules refuses a policy that spells policy-override while
// any server in any region is older than minWanderVersionPolicyOverride, and
// logs a deprecation warning for the legacy name, which every version reads. It
// treats operator capabilities the same way.
func checkPolicyRules(logger hclog.Logger, members []serf.Member, idx int, p *structs.ACLPolicy) error {
	parsed, err := policy.Parse(p.Rules)
	if err != nil {
		return structs.NewErrRPCCodedf(http.StatusBadRequest, "policy %d invalid: %v", idx, err)
	}
	if parsed.UsesLegacyPolicyOverride {
		logger.Warn("ACL policy uses a deprecated capability name",
			"policy", p.Name, "capability", policy.LegacyNamespaceCapabilityPolicyOverride,
			"replacement", policy.NamespaceCapabilityPolicyOverride)
	}
	if parsed.UsesPolicyOverride && !ServersMeetMinimumWanderVersion(members, AllRegions, minWanderVersionPolicyOverride) {
		return structs.NewErrRPCCoded(http.StatusBadRequest, fmt.Sprintf(
			"policy %d uses %q, which needs every server in every region on Wander %s or later; use %q until then",
			idx, policy.NamespaceCapabilityPolicyOverride, minWanderVersionPolicyOverride,
			policy.LegacyNamespaceCapabilityPolicyOverride))
	}
	if unknown := parsed.Operator.UnknownCapabilities(); len(unknown) > 0 {
		logger.Warn("ACL policy uses operator capabilities that are not known and grant nothing",
			"policy", p.Name, "capabilities", unknown)
	}
	if parsed.Operator != nil && parsed.Operator.Policy == "" &&
		!ServersMeetMinimumWanderVersion(members, AllRegions, minWanderVersionOperatorCapabilities) {
		return structs.NewErrRPCCoded(http.StatusBadRequest, fmt.Sprintf(
			"policy %d has an operator block without policy, which needs every server in every region on Wander %s or later",
			idx, minWanderVersionOperatorCapabilities))
	}
	return nil
}
