// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

const (
	claimID1 = "bbbb1111-0000-4000-8000-000000000001"
	claimID2 = "bbbb2222-0000-4000-8000-000000000002"
	claimID3 = "dddd3333-0000-4000-8000-000000000003"
)

func withClaims(f *fakeHostOps) *fakeHostOps {
	f.claims = []*api.HostVolumeClaim{
		{ID: claimID1, Namespace: "default", JobID: "job-a", TaskGroupName: "web", VolumeID: hostIDPlugin, VolumeName: "data", AllocID: "alloc-1"},
		{ID: claimID2, Namespace: "default", JobID: "job-b", TaskGroupName: "db", VolumeID: hostIDRegistered, VolumeName: "state", AllocID: "alloc-2"},
		{ID: claimID3, Namespace: "ns-c", JobID: "job-c", TaskGroupName: "web", VolumeID: hostIDOther, VolumeName: "data", AllocID: "alloc-3"},
	}
	return f
}

func runClaimList(t *testing.T, f *fakeHostOps, args ...string) (int, *cli.MockUi) {
	t.Helper()
	ui := cli.NewMockUi()
	cmd := &VolumeClaimListCommand{Meta: Meta{Ui: ui}}
	return cmd.Run(append([]string{"-address=" + f.URL}, args...)), ui
}

func runClaimDelete(t *testing.T, f *fakeHostOps, ui *cli.MockUi, term bool, args ...string) int {
	t.Helper()
	cmd := &VolumeClaimDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(term)}
	return cmd.Run(append([]string{"-address=" + f.URL}, args...))
}

func TestVolumeClaimList_Table(t *testing.T) {
	ci.Parallel(t)

	f := withClaims(newFakeHostOps(t))
	code, ui := runClaimList(t, f)
	must.Eq(t, 0, code)
	out := ui.OutputWriter.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	must.Eq(t, "ID Namespace Job ID Volume ID Volume Name", strings.Join(strings.Fields(lines[0]), " "))
	must.Len(t, 3, lines, must.Sprint("two claims in the default namespace and a header"))
	must.StrContains(t, out, "bbbb1111  default")
	must.StrNotContains(t, out, claimID1, must.Sprint("short IDs unless -verbose"))
	must.StrNotContains(t, out, "job-c")

	code, ui = runClaimList(t, f, "-verbose")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), claimID1)
	must.StrContains(t, ui.OutputWriter.String(), hostIDPlugin)
}

func TestVolumeClaimList_Filters(t *testing.T) {
	ci.Parallel(t)

	f := withClaims(newFakeHostOps(t))
	code, ui := runClaimList(t, f, "-job", "job-a", "-group", "web", "-volume-name", "data")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "job-a")
	must.StrNotContains(t, ui.OutputWriter.String(), "job-b")
	q := f.reads("/v1/volumes/claims")[0].Query
	must.Eq(t, "job-a", q.Get("job_id"))
	must.Eq(t, "web", q.Get("task_group"))
	must.Eq(t, "data", q.Get("volume_name"))

	code, ui = runClaimList(t, f, "-namespace", "*")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "job-c")
}

func TestVolumeClaimList_PrefixSendsClaimIDOnly(t *testing.T) {
	ci.Parallel(t)

	f := withClaims(newFakeHostOps(t))
	code, ui := runClaimList(t, f, "bbbb")
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	calls := f.reads("/v1/volumes/claims")
	must.Len(t, 1, calls)
	must.Eq(t, "bbbb", calls[0].Query.Get("claim_id"))
	must.Eq(t, "", calls[0].Query.Get("prefix"))
	must.Eq(t, "", calls[0].Query.Get("filter"))
	must.StrContains(t, ui.OutputWriter.String(), "bbbb1111")
	must.StrContains(t, ui.OutputWriter.String(), "bbbb2222")

	// One match shows the claim in full.
	code, ui = runClaimList(t, f, "bbbb1")
	must.Eq(t, 0, code)
	out := ui.OutputWriter.String()
	for _, want := range []string{claimID1, "job-a", "web", "alloc-1", hostIDPlugin, "data", "default"} {
		must.StrContains(t, out, want)
	}
}

func TestVolumeClaimList_Empty(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runClaimList(t, f)
	must.Eq(t, 0, code)
	must.Eq(t, "No task group host volume claims found.\n", ui.OutputWriter.String())

	code, ui = runClaimList(t, f, "nothing")
	must.Eq(t, 0, code)
	must.Eq(t, "No task group host volume claims found.\n", ui.OutputWriter.String())
}

func TestVolumeClaimList_TooManyArgs(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runClaimList(t, f, "a", "b")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "takes no arguments or one")
	must.SliceEmpty(t, f.calls)
}

func TestVolumeClaimDelete_Prompt(t *testing.T) {
	ci.Parallel(t)

	f := withClaims(newFakeHostOps(t))
	ui := hostUI("y")
	code := runClaimDelete(t, f, ui, true, "bbbb1")
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))

	out := ui.OutputWriter.String()
	must.StrContains(t, out, claimID1)
	must.StrContains(t, out, "job-a")
	must.StrContains(t, out, "will no longer stick to the volume on its next reschedule or migration")
	must.StrContains(t, out, "[y/N]")
	must.StrContains(t, out, "Task group host volume claim "+claimID1+" successfully deleted")

	muts := f.mutations()
	must.Len(t, 1, muts)
	must.Eq(t, http.MethodDelete, muts[0].Method)
	must.Eq(t, "/v1/volumes/claim/"+claimID1, muts[0].Path)
	// Resolution was by claim_id, and the namespace is that of the claim.
	must.Eq(t, "bbbb1", f.reads("/v1/volumes/claims")[0].Query.Get("claim_id"))
	must.Eq(t, "default", muts[0].Query.Get("namespace"))
}

func TestVolumeClaimDelete_Confirmation(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		term    bool
		answer  string
		args    []string
		code    int
		mutated bool
	}{
		{"no terminal no -y", false, "", nil, 1, false},
		{"-y no terminal", false, "", []string{"-y"}, 0, true},
		{"terminal y", true, "y", nil, 0, true},
		{"terminal n", true, "n", nil, 0, false},
		{"terminal yes not exact", true, "yes", nil, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := withClaims(newFakeHostOps(t))
			ui := hostUI(tc.answer)
			code := runClaimDelete(t, f, ui, tc.term, append(tc.args, claimID1)...)
			must.Eq(t, tc.code, code)
			must.Eq(t, tc.mutated, len(f.mutations()) == 1)
		})
	}
}

func TestVolumeClaimDelete_AmbiguousAndMissing(t *testing.T) {
	ci.Parallel(t)

	f := withClaims(newFakeHostOps(t))
	ui := hostUI("y")
	code := runClaimDelete(t, f, ui, true, "-y", "bbbb")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Prefix matched multiple claims")
	must.StrContains(t, ui.ErrorWriter.String(), claimID1)
	must.StrContains(t, ui.ErrorWriter.String(), claimID2)
	must.SliceEmpty(t, f.mutations())

	ui = hostUI("y")
	code = runClaimDelete(t, f, ui, true, "-y", "zzzz")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), `No claims with prefix or ID "zzzz" found`)
	must.SliceEmpty(t, f.mutations())

	ui = hostUI("")
	must.Eq(t, 1, runClaimDelete(t, f, ui, true))
	must.StrContains(t, ui.ErrorWriter.String(), "takes one argument")
}

func TestVolumeClaimDelete_NamespaceAndServerError(t *testing.T) {
	ci.Parallel(t)

	f := withClaims(newFakeHostOps(t))
	code := runClaimDelete(t, f, hostUI(""), false, "-namespace", "*", "-y", "dddd")
	must.Eq(t, 0, code)
	must.Eq(t, "ns-c", f.mutations()[0].Query.Get("namespace"))

	f = withClaims(newFakeHostOps(t))
	f.mutateStatus, f.mutateBody = http.StatusForbidden, "Permission denied"
	ui := hostUI("")
	code = runClaimDelete(t, f, ui, false, "-y", claimID1)
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error deleting claim:")
	must.StrContains(t, ui.ErrorWriter.String(), "Permission denied")
	must.StrNotContains(t, ui.OutputWriter.String(), "successfully deleted")
}

// The prompt takes no lock: a claim that another caller deleted, or that an
// allocation took up, between the lookup and the delete is answered by the
// server, and the command reports that answer and not a success.
func TestVolumeClaimDelete_ChangedAfterLookup(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"claim deleted by another caller", http.StatusNotFound, "claim not found"},
		{"claim taken up by an allocation", http.StatusConflict, "claim in use"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := withClaims(newFakeHostOps(t))
			f.mutateStatus, f.mutateBody = tc.status, tc.body
			ui := hostUI("y")
			code := runClaimDelete(t, f, ui, true, claimID1)
			must.Eq(t, 1, code)
			must.StrContains(t, ui.ErrorWriter.String(), "Error deleting claim:")
			must.StrContains(t, ui.ErrorWriter.String(), tc.body)
			must.StrNotContains(t, ui.OutputWriter.String(), "successfully deleted")
			// The claim was resolved first and the delete was tried once.
			must.Len(t, 1, f.reads("/v1/volumes/claims"))
			must.Len(t, 1, f.mutations())
		})
	}
}

// A claim list against a real agent has no claims and says so; a sticky
// allocation is not available in this test, so claim deletion is covered by
// the fake server tests above.
func TestVolumeClaimList_RealAgent(t *testing.T) {
	ci.Parallel(t)

	_, client, url := testServer(t, true, nil)
	waitForNodes(t, client)

	ui := cli.NewMockUi()
	code := (&VolumeClaimListCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, "-job", "job-a", "-verbose"})
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	must.Eq(t, "No task group host volume claims found.\n", ui.OutputWriter.String())

	ui = cli.NewMockUi()
	code = (&VolumeClaimDeleteCommand{Meta: Meta{Ui: ui}, isTerminal: fakeTerminal(false)}).Run([]string{"-address=" + url, "-y", "aaaa"})
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), `No claims with prefix or ID "aaaa" found`)
}
