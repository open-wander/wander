// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/command/agent"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

func TestACLPolicySelfCommand_Run(t *testing.T) {
	ci.Parallel(t)

	srv, _, url := testServer(t, true, func(c *agent.Config) { c.ACL.Enabled = true })
	defer srv.Shutdown()

	policy, other := mock.ACLPolicy(), mock.ACLPolicy()
	policy.JobACL = &structs.JobACL{Namespace: "default", JobID: "billing", Group: "api"}
	policy.SetHash()
	store := srv.Agent.Server().State()
	must.NoError(t, store.UpsertACLPolicies(structs.MsgTypeTestSetup, 1000, []*structs.ACLPolicy{policy, other}))
	token := mock.ACLToken()
	token.Policies = []string{policy.Name}
	must.NoError(t, store.UpsertACLTokens(structs.MsgTypeTestSetup, 1001, []*structs.ACLToken{token}))

	run := func(args ...string) (int, string) {
		ui := cli.NewMockUi()
		cmd := &ACLPolicySelfCommand{Meta: Meta{Ui: ui, flagAddress: url}}
		return cmd.Run(append([]string{"-address=" + url}, args...)), ui.OutputWriter.String()
	}
	for _, format := range [][]string{nil, {"-json"}} {
		code, out := run(append(format, "-token="+token.SecretID)...)
		must.Zero(t, code)
		must.StrContains(t, out, policy.Name)
		must.StrContains(t, out, "billing")
		must.StrNotContains(t, out, other.Name)
	}
	code, out := run("-token=" + srv.RootToken.SecretID)
	must.Zero(t, code)
	must.StrContains(t, out, "No policies found")
	code, _ = run("extra")
	must.One(t, code)
}
