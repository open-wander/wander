// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestJobStartCommand_Run(t *testing.T) {
	ci.Parallel(t)

	srv, client, url := testServer(t, false, nil)
	defer srv.Shutdown()

	run := func(args ...string) (int, string, string) {
		ui := cli.NewMockUi()
		cmd := &JobStartCommand{Meta: Meta{Ui: ui, flagAddress: url}}
		code := cmd.Run(append([]string{"-address=" + url}, args...))
		return code, ui.OutputWriter.String(), ui.ErrorWriter.String()
	}

	code, _, errOut := run()
	must.One(t, code)
	must.StrContains(t, errOut, "This command takes one argument")
	code, _, errOut = run("missing")
	must.One(t, code)
	must.StrContains(t, errOut, "No job(s) with prefix or ID")

	job := testJob("start-me")
	source := &api.JobSubmission{Source: "job \"start-me\" {}", Format: "hcl2"}
	_, _, err := client.Jobs().RegisterOpts(job, &api.RegisterOptions{Submission: source}, nil)
	must.NoError(t, err)

	code, _, errOut = run("start-me")
	must.One(t, code)
	must.StrContains(t, errOut, "is not stopped")

	_, _, err = client.Jobs().Deregister("start-me", false, nil)
	must.NoError(t, err)
	stopped, _, err := client.Jobs().Info("start-me", nil)
	must.NoError(t, err)
	must.True(t, *stopped.Stop)

	code, out, errOut := run("-detach", "start-me")
	must.Zero(t, code, must.Sprint(errOut))
	must.StrContains(t, out, "Evaluation ID: ")

	started, _, err := client.Jobs().Info("start-me", nil)
	must.NoError(t, err)
	must.False(t, *started.Stop)
	must.Greater(t, *stopped.Version, *started.Version)
	must.Eq(t, stopped.TaskGroups, started.TaskGroups)
	sub, _, err := client.Jobs().Submission("start-me", int(*started.Version), nil)
	must.NoError(t, err)
	must.Eq(t, source.Source, sub.Source)
}
