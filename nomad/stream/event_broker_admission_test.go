// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package stream

import (
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

// TestACLAllowsTopic_JobAdmission checks who may follow the admission records.
// A record names job fields and violation codes and never their values, so
// whoever may read a job may read what admission did to it, and nothing more is
// asked of them.
func TestACLAllowsTopic_JobAdmission(t *testing.T) {
	ci.Parallel(t)

	aclFor := func(t *testing.T, rules string) *acl.ACL {
		t.Helper()
		policy, err := acl.Parse(rules)
		must.NoError(t, err)
		aclObj, err := acl.NewACL(false, []*acl.Policy{policy})
		must.NoError(t, err)
		return aclObj
	}

	readJob := aclFor(t, mock.NamespacePolicy(
		structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob}))
	must.True(t, aclAllowsTopic(readJob, structs.TopicJobAdmission, structs.DefaultNamespace))

	// Another namespace is another matter.
	must.False(t, aclAllowsTopic(readJob, structs.TopicJobAdmission, "other"))

	// A token that may submit a job but not read one is not given the records
	// either: read-job is the capability the topic asks for.
	submitOnly := aclFor(t, mock.NamespacePolicy(
		structs.DefaultNamespace, "", []string{acl.NamespaceCapabilitySubmitJob}))
	must.False(t, aclAllowsTopic(submitOnly, structs.TopicJobAdmission, structs.DefaultNamespace))

	management, err := acl.NewACL(true, nil)
	must.NoError(t, err)
	must.True(t, aclAllowsTopic(management, structs.TopicJobAdmission, structs.DefaultNamespace))
}
