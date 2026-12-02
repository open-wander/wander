// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Runbook Rehearsal
//
// Project: Wander
//
// Runs the migration rehearsal of docs/operations/dynamic-host-volumes.md on the
// integration cluster: a synthetic directory that already exists on a client is
// registered, a job verifies a marker in it, the client restarts, the marker is
// verified again, and a deregister keeps the data; then a plugin-created
// directory is deleted with its volume. The specifications, the job and every
// command line come from the runbook text: the test fails if a committed file
// or a command is not in the document, so the document cannot drift from what
// is run. Every name and ID is synthetic.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

const (
	// runbookPath is the document the rehearsal runs, from this directory.
	runbookPath = "../docs/operations/dynamic-host-volumes.md"

	// rehearsalDir is where the rehearsal puts its files in the client
	// container, which is the directory the runbook's commands run in.
	rehearsalDir = "/tmp/rehearsal"

	// The synthetic directory that exists before the volume is registered, and
	// the marker the job checks.
	rehearsalPath   = "/srv/rehearsal-data"
	rehearsalMarker = "rehearsal-marker"

	// rehearsalNodePlaceholder is the text of the committed specifications the
	// operator replaces with the ID of the node.
	rehearsalNodePlaceholder = "NODE_ID"

	// rehearsalMarkerLog is what the job prints once it has read the marker.
	rehearsalMarkerLog = "marker-verified"
)

// licenceHeader matches the comment block every committed file starts with. The
// runbook shows the files without it.
var licenceHeader = regexp.MustCompile(`\A(?:# (?:Copyright|SPDX)[^\n]*\n)+\n?`)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// rehearsal runs the commands of the runbook in one client container.
type rehearsal struct {
	t       *testing.T
	runbook string
	svc     string
	env     string
}

// committedFile returns the text of jobs/<name> without its licence header,
// and fails the test unless the runbook shows that text exactly.
func (r *rehearsal) committedFile(name string) string {
	r.t.Helper()
	raw, err := os.ReadFile(filepath.Join("jobs", name))
	must.NoError(r.t, err)
	text := strings.TrimSpace(licenceHeader.ReplaceAllString(string(raw), ""))
	must.StrContains(r.t, r.runbook, text,
		must.Sprintf("jobs/%s is not in %s", name, runbookPath))
	return text
}

// putFile writes text as name in the rehearsal directory of the container.
func (r *rehearsal) putFile(name, text string) {
	r.t.Helper()
	ctr, err := cluster.ServiceContainer(context.Background(), r.svc)
	must.NoError(r.t, err)
	err = ctr.CopyToContainer(context.Background(), []byte(text+"\n"), rehearsalDir+"/"+name, 0o644)
	must.NoError(r.t, err)
}

// run runs one command line of the runbook in the rehearsal directory and
// returns its output. The test fails first if the runbook does not hold the
// line, so what runs is what the document says. The extra variables are
// exported for this command only.
func (r *rehearsal) run(cmd string, vars ...string) string {
	r.t.Helper()
	must.StrContains(r.t, r.runbook, cmd, must.Sprintf("command is not in %s", runbookPath))
	return mustExec(r.t, r.svc, "sh", "-c",
		fmt.Sprintf("cd %s && export %s %s && %s", rehearsalDir, r.env, strings.Join(vars, " "), cmd))
}

// waitMarkerVerified waits until the task of the allocation has printed that it
// read the marker.
func waitMarkerVerified(t *testing.T, allocID string) {
	t.Helper()
	eventually(t, jobTimeout, func() error {
		out, err := allocFile(admin(), allocID, "alloc/logs/check.stdout.0")
		if err != nil {
			return err
		}
		if !strings.Contains(out, rehearsalMarkerLog) {
			return fmt.Errorf("the task has not verified the marker: %q", out)
		}
		return nil
	})
}

// -------------------------------------------------------------------------
// TESTS
// -------------------------------------------------------------------------

// TestRunbook_Rehearsal runs the migration rehearsal of the runbook. It fails if
// the runbook and the committed files differ, if a step does not hold, or if
// the deregister removes the directory, and in the second half if the delete
// leaves the directory or the record.
func TestRunbook_Rehearsal(t *testing.T) {
	doc, err := os.ReadFile(runbookPath)
	must.NoError(t, err, must.Sprintf("the rehearsal needs %s", runbookPath))

	node := clientNodes(t)[2]
	token, _, err := admin().ACLTokens().Create(&api.ACLToken{Name: "rehearsal-" + unique(), Type: "management"}, nil)
	must.NoError(t, err)
	t.Cleanup(func() { _, _ = admin().ACLTokens().Delete(token.AccessorID, nil) })

	r := &rehearsal{
		t:       t,
		runbook: string(doc),
		svc:     node.Service,
		env:     "WANDER_ADDR=http://127.0.0.1:4646 WANDER_TOKEN=" + token.SecretID,
	}
	mustExec(t, r.svc, "mkdir", "-p", rehearsalDir)
	t.Cleanup(func() { execIn(r.svc, "rm", "-rf", rehearsalDir, rehearsalPath) })

	// The warning about Raft state comes before the first command that writes it.
	// The sentence may wrap in the document, so the check reads it with its
	// white space folded.
	flat := strings.Join(strings.Fields(r.runbook), " ")
	warning := strings.Index(flat, "Wander does not import or convert Raft state")
	must.True(t, warning >= 0, must.Sprint("the runbook has no Raft state warning"))
	for _, write := range []string{"wander volume register", "wander volume create", "/v1/volume/host/create", "/v1/volume/host/register"} {
		if at := strings.Index(flat, write); at >= 0 {
			must.True(t, warning < at, must.Sprintf("the Raft state warning must come before the first %q", write))
		}
	}
	must.StrContains(t, flat, "wander volume register")

	volumeSpec := r.committedFile("rehearsal-volume.hcl")
	createSpec := r.committedFile("rehearsal-create.hcl")
	jobSpec := r.committedFile("rehearsal.wander.hcl")

	// Step 1: a pre-existing directory with a marker, on one client.
	r.run("mkdir -p /srv/rehearsal-data && echo rehearsal-marker > /srv/rehearsal-data/marker")
	t.Cleanup(func() { restoreAgent(t, node.Service) })

	// Step 2: register it with the spec of the runbook.
	nodeIDs := r.run("wander node status -self -short")
	must.StrContains(t, nodeIDs, node.ID[:8])
	r.putFile("rehearsal-volume.hcl", strings.ReplaceAll(volumeSpec, rehearsalNodePlaceholder, node.ID))
	r.run("wander volume register rehearsal-volume.hcl")
	var volID string
	eventually(t, volumeTimeout, func() error {
		list, _, err := admin().HostVolumes().List(&api.HostVolumeListRequest{NodeID: node.ID}, nil)
		if err != nil {
			return err
		}
		for _, v := range list {
			if v.Name == "rehearsal-data" {
				volID = v.ID
				return nil
			}
		}
		return fmt.Errorf("no volume named rehearsal-data on %s", node.Service)
	})
	t.Cleanup(func() { removeVolume(t, "default", volID, true) })
	vol := waitVolumeReady(t, admin(), "default", volID)
	must.Eq(t, api.HostVolumeOriginRegistered, vol.Origin)
	must.Eq(t, rehearsalPath, vol.HostPath)
	listing := r.run("wander volume status -type host")
	must.StrContains(t, listing, "rehearsal-data")
	must.StrContains(t, listing, "ready")

	// Step 3: a job that reads the marker and checks it.
	r.putFile("rehearsal.wander.hcl", jobSpec)
	t.Cleanup(func() { _, _, _ = admin().Jobs().Deregister("rehearsal", true, nil) })
	r.run("wander job run -detach rehearsal.wander.hcl")
	first := runningAllocs(t, admin(), "rehearsal", 1)[0]
	must.Eq(t, node.ID, first.NodeID)
	waitMarkerVerified(t, first.ID)
	must.Eq(t, rehearsalMarker, r.run("wander alloc exec -job rehearsal cat /data/marker"))

	// Step 4: restart the client.
	agentctl(t, node.Service, "restart")
	waitAgentUp(t, node.Service)

	// The allocation of step 3 kept running across the restart, and exec must
	// still reach it. The executor was started by the agent that has exited.
	eventually(t, failureTimeout, func() error {
		a, _, err := admin().Allocations().Info(first.ID, nil)
		if err != nil {
			return err
		}
		if a.ClientStatus != api.AllocClientStatusRunning {
			return fmt.Errorf("allocation %s is %s", first.ID, a.ClientStatus)
		}
		return nil
	})
	must.Eq(t, rehearsalMarker, r.run("wander alloc exec -job rehearsal cat /data/marker"))

	// Step 5: the volume is ready again and the marker is the same, on the
	// host and for a new run of the job.
	eventually(t, failureTimeout, func() error {
		n, _, err := admin().Nodes().Info(node.ID, nil)
		if err != nil {
			return err
		}
		if n.Status != api.NodeStatusReady {
			return fmt.Errorf("node is %s", n.Status)
		}
		info := n.HostVolumes["rehearsal-data"]
		if info == nil || info.ID != volID || info.Path != rehearsalPath {
			return fmt.Errorf("node advertises %+v, want %s at %s", info, volID, rehearsalPath)
		}
		return nil
	})
	waitVolumeReady(t, admin(), "default", volID)
	must.Eq(t, rehearsalMarker, r.run("cat /srv/rehearsal-data/marker"))
	r.run("wander job stop -detach rehearsal")
	waitAllocsStopped(t, "default", "rehearsal")
	r.run("wander job run -detach rehearsal.wander.hcl")
	second := runningAllocs(t, admin(), "rehearsal", 1)[0]
	must.NotEq(t, first.ID, second.ID)
	must.Eq(t, node.ID, second.NodeID)
	waitMarkerVerified(t, second.ID)

	// Step 6: stop the job, deregister, and the directory and marker stay.
	r.run("wander job stop -detach rehearsal")
	waitAllocsStopped(t, "default", "rehearsal")
	r.run(`wander volume deregister -type host -y "$VOLUME_ID"`, "VOLUME_ID="+volID)
	must.NoError(t, volumeGone("default", volID))
	must.True(t, dirExists(t, node.Service, rehearsalPath),
		must.Sprint("deregister removed the directory"))
	must.Eq(t, rehearsalMarker, r.run("cat /srv/rehearsal-data/marker"))

	// Step 7: a plugin-created volume, and its delete.
	r.putFile("rehearsal-create.hcl", strings.ReplaceAll(createSpec, rehearsalNodePlaceholder, node.ID))
	r.run("wander volume create rehearsal-create.hcl")
	var disposable *api.HostVolumeStub
	eventually(t, volumeTimeout, func() error {
		list, _, err := admin().HostVolumes().List(&api.HostVolumeListRequest{NodeID: node.ID}, nil)
		if err != nil {
			return err
		}
		for _, v := range list {
			if v.Name == "rehearsal-disposable" {
				disposable = v
				return nil
			}
		}
		return fmt.Errorf("no volume named rehearsal-disposable on %s", node.Service)
	})
	t.Cleanup(func() { removeVolume(t, "default", disposable.ID, false) })
	made := waitVolumeReady(t, admin(), "default", disposable.ID)
	must.Eq(t, volumesRoot+made.ID, made.HostPath)
	must.True(t, dirExists(t, node.Service, made.HostPath))
	r.run(`ls -d /var/lib/wander/host_volumes/"$VOLUME_ID"`, "VOLUME_ID="+made.ID)

	r.run(`wander volume delete -type host -y "$VOLUME_ID"`, "VOLUME_ID="+made.ID)
	must.NoError(t, volumeGone("default", made.ID))
	must.False(t, dirExists(t, node.Service, made.HostPath),
		must.Sprint("delete left the plugin directory"))
}
