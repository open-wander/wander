// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Dynamic Host Volume Release Tests
//
// Project: Wander
//
// The behaviours of dynamic host volumes that only a real cluster can show:
// where a create is placed by pool and constraint and what it reports when no
// node fits, a client restarted with its own ACLs on, a sticky job whose node is
// down, and a job that waits for the single writer of a volume. Every name and
// ID is synthetic.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"fmt"
	"strings"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

const (
	// Fixed texts of the scheduler's reasons, from scheduler/feasible.go.
	reasonMissingVolume = "missing compatible host volumes"
	reasonNoFreeWriter  = "has no free writer claim"

	// aclDropIn is a config file the agent reads along with client.hcl, because
	// it starts with -config=/etc/wander.
	aclDropIn = "/etc/wander/acl.hcl"
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// uniqueIDConstraint returns constraints that only the node with this unique ID
// satisfies.
func uniqueIDConstraint(nodeID string) []*api.Constraint {
	return []*api.Constraint{{LTarget: "${node.unique.id}", Operand: "=", RTarget: nodeID}}
}

// failedReasons returns every reason the scheduler gave, over all evaluations
// of the job, for filtering nodes out of a placement that failed.
func failedReasons(t *testing.T, ns, jobID string) map[string]int {
	t.Helper()
	evals, _, err := admin().Jobs().Evaluations(jobID, &api.QueryOptions{Namespace: ns})
	must.NoError(t, err)
	reasons := map[string]int{}
	for _, e := range evals {
		for _, m := range e.FailedTGAllocs {
			for reason, n := range m.ConstraintFiltered {
				reasons[reason] += n
			}
		}
	}
	return reasons
}

// hasReason reports whether one of the reasons contains text.
func hasReason(reasons map[string]int, text string) bool {
	for r := range reasons {
		if strings.Contains(r, text) {
			return true
		}
	}
	return false
}

// allocsOf returns every alloc of the job, in any state.
func allocsOf(t *testing.T, ns, jobID string) []*api.AllocationListStub {
	t.Helper()
	allocs, _, err := admin().Jobs().Allocations(jobID, true, &api.QueryOptions{Namespace: ns})
	must.NoError(t, err)
	return allocs
}

// -------------------------------------------------------------------------
// CREATE PLACEMENT
// -------------------------------------------------------------------------

// TestHostVolumes_CreatePlacement proves a create without a node ID is placed
// by the node pool and the constraints of the request on a real cluster, and
// that a create no node can take is accepted and reported as failed with the
// counts of what filtered the nodes, not an error.
func TestHostVolumes_CreatePlacement(t *testing.T) {
	nodes := clientNodes(t)
	sfx := unique()

	// --- a constraint that one node satisfies decides the node ---
	for _, want := range []clientNode{nodes[2], nodes[0]} {
		vol := newVolume("default", "it-place-"+unique(), "")
		vol.Constraints = uniqueIDConstraint(want.ID)
		got := createVolumeFrom(t, admin(), vol)
		must.Eq(t, want.ID, got.NodeID)
		must.Eq(t, "default", got.NodePool)
		must.True(t, dirExists(t, want.Service, got.HostPath))
	}

	// --- the node pool of the request is a filter too ---
	vol := newVolume("default", "it-pool-"+unique(), "")
	vol.NodePool = "default"
	vol.Constraints = uniqueIDConstraint(nodes[1].ID)
	must.Eq(t, nodes[1].ID, createVolumeFrom(t, admin(), vol).NodeID)

	// --- a pool with no nodes: every node is counted under node_pool ---
	pool := "it-empty-" + sfx
	_, err := admin().NodePools().Register(&api.NodePool{Name: pool}, nil)
	must.NoError(t, err)
	t.Cleanup(func() {
		if _, err := admin().NodePools().Delete(pool, nil); err != nil {
			t.Logf("delete pool %s: %v", pool, err)
		}
	})
	vol = newVolume("default", "it-nopool-"+unique(), "")
	vol.NodePool = pool
	failed := createRaw(t, admin(), vol)
	must.Eq(t, api.HostVolumeStateFailed, failed.State)
	must.Eq(t, fmt.Sprintf("no_eligible_node: node_pool=%d", len(nodes)), failed.StatusDescription)
	must.Eq(t, "", failed.NodeID)
	stored, _, err := admin().HostVolumes().Info(failed.ID, &api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	must.Eq(t, api.HostVolumeStateFailed, stored.State)

	// --- a constraint nothing satisfies: every node is counted under it ---
	vol = newVolume("default", "it-impossible-"+unique(), "")
	vol.Constraints = uniqueIDConstraint("no-such-node-" + sfx)
	failed = createRaw(t, admin(), vol)
	must.Eq(t, api.HostVolumeStateFailed, failed.State)
	must.Eq(t, fmt.Sprintf("no_eligible_node: constraint=%d", len(nodes)), failed.StatusDescription)
	must.StrNotContains(t, failed.StatusDescription, sfx)
	for _, n := range nodes {
		must.StrNotContains(t, failed.StatusDescription, n.ID)
	}

	// --- a named node of another pool is refused, and nothing is recorded ---
	vol = newVolume("default", "it-mismatch-"+unique(), nodes[0].ID)
	vol.NodePool = pool
	vol.PluginID = mkdirPlugin
	_, _, err = admin().HostVolumes().Create(&api.HostVolumeCreateRequest{Volume: vol},
		&api.WriteOptions{Namespace: "default"})
	must.Eq(t, 400, httpStatus(err))
	must.StrContains(t, err.Error(), "node_pool_mismatch")
	list, _, err := admin().HostVolumes().List(&api.HostVolumeListRequest{},
		&api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	for _, v := range list {
		must.NotEq(t, vol.Name, v.Name)
	}
}

// -------------------------------------------------------------------------
// CLIENT RESTART WITH CLIENT ACLS
// -------------------------------------------------------------------------

// TestHostVolumes_ClientRestartWithACL is TestHostVolumes_ClientRestart for a
// client that comes back with its own ACLs on: the volume is advertised again
// with the same ID and path, the record is ready, the data is intact and the
// alloc is the same and runs. The ACL setting goes in a file next to
// client.hcl, which the test removes again whatever the outcome.
func TestHostVolumes_ClientRestartWithACL(t *testing.T) {
	node := clientNodes(t)[0]
	name := "it-acl-restart-" + unique()
	vol := createVolume(t, admin(), "default", name, node.ID)
	mustExec(t, node.Service, "sh", "-c", "echo kept > "+vol.HostPath+"/marker")
	jobID := volumeJob(t, "it-acl-restart-"+unique(), name, "exec sleep 1000000", nil)
	alloc := runningAllocs(t, admin(), jobID, 1)[0]

	// Registered last so that it runs first: the agent is brought back
	// without ACLs before the job and the volume are removed.
	t.Cleanup(func() {
		if out, code, err := execIn(node.Service, "rm", "-f", aclDropIn); err != nil || code != 0 {
			t.Logf("remove %s: %v %d %s", aclDropIn, err, code, out)
		}
		if out, code, err := execIn(node.Service, "agentctl", "restart"); err != nil || code != 0 {
			t.Logf("agentctl restart in %s: %v %d %s", node.Service, err, code, out)
		}
		restoreAgent(t, node.Service)
	})
	mustExec(t, node.Service, "sh", "-c", fmt.Sprintf("printf 'acl {\\n  enabled = true\\n}\\n' > %s", aclDropIn))
	agentctl(t, node.Service, "restart")
	waitAgentUp(t, node.Service)

	// --- the client really enforces ACLs now: its API refuses a call with no token ---
	eventually(t, failureTimeout, func() error {
		out, _, err := execIn(node.Service, "curl", "-s", "-o", "/dev/null", "-w", "%{http_code}",
			"http://127.0.0.1:4646/v1/agent/self")
		if err != nil {
			return err
		}
		if out != "403" {
			return fmt.Errorf("client answered %s without a token, want 403", out)
		}
		return nil
	})

	eventually(t, failureTimeout, func() error {
		n, _, err := admin().Nodes().Info(node.ID, nil)
		if err != nil {
			return err
		}
		if n.Status != api.NodeStatusReady {
			return fmt.Errorf("node is %s", n.Status)
		}
		info := n.HostVolumes[name]
		if info == nil || info.ID != vol.ID || info.Path != vol.HostPath {
			return fmt.Errorf("node advertises %+v, want %s at %s", info, vol.ID, vol.HostPath)
		}
		return nil
	})
	got := waitVolumeReady(t, admin(), "default", vol.ID)
	must.Eq(t, vol.HostPath, got.HostPath)
	must.Eq(t, "kept", mustExec(t, node.Service, "cat", vol.HostPath+"/marker"))

	again := runningAllocs(t, admin(), jobID, 1)
	must.Eq(t, alloc.ID, again[0].ID)
}

// -------------------------------------------------------------------------
// STICKY JOB WHILE ITS NODE IS DOWN
// -------------------------------------------------------------------------

// TestHostVolumes_NodeDownHoldsReplacement proves that when the node of a
// sticky job goes down its alloc is marked lost, the replacement is not placed
// on another node although each node has a volume of that name, the scheduler
// says why, the claim and the volume record stay, and the job is placed on the
// same volume once the node returns.
func TestHostVolumes_NodeDownHoldsReplacement(t *testing.T) {
	name := "it-down-sticky-" + unique()
	for _, node := range clientNodes(t) {
		createVolume(t, admin(), "default", name, node.ID)
	}
	jobID := "it-down-sticky-" + unique()
	volumeJob(t, jobID, name, "exec sleep 1000000", map[string]string{"sticky": "true"})
	first := runningAllocs(t, admin(), jobID, 1)[0]
	claims, _, err := admin().HostVolumes().ListClaims(&api.HostVolumeClaimListRequest{JobID: jobID},
		&api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	must.Len(t, 1, claims)
	claim := claims[0]
	home := first.NodeID
	svc := serviceOfNode(t, home)

	t.Cleanup(func() { restoreAgent(t, svc) })
	agentctl(t, svc, "stop")

	// --- the node is down, its alloc is lost and its volume is held back ---
	eventually(t, failureTimeout, func() error {
		n, _, err := admin().Nodes().Info(home, nil)
		if err != nil {
			return err
		}
		if n.Status != api.NodeStatusDown {
			return fmt.Errorf("node is %s", n.Status)
		}
		return nil
	})
	eventually(t, failureTimeout, func() error {
		a, _, err := admin().Allocations().Info(first.ID, nil)
		if err != nil {
			return err
		}
		if a.ClientStatus != api.AllocClientStatusLost {
			return fmt.Errorf("alloc %s is %s, want lost", a.ID, a.ClientStatus)
		}
		return nil
	})

	// --- the replacement is evaluated, found no node, and is not placed ---
	eventually(t, failureTimeout, func() error {
		if reasons := failedReasons(t, "default", jobID); !hasReason(reasons, reasonMissingVolume) {
			return fmt.Errorf("reasons so far: %v", reasons)
		}
		return nil
	})
	for _, a := range allocsOf(t, "default", jobID) {
		must.Eq(t, home, a.NodeID, must.Sprintf("alloc %s was placed away from the claimed node", a.ID))
	}
	reasons := failedReasons(t, "default", jobID)
	for reason := range reasons {
		must.StrNotContains(t, reason, claim.VolumeID)
		must.StrNotContains(t, reason, name)
	}
	held, _, err := admin().HostVolumes().Info(claim.VolumeID, &api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	must.Eq(t, api.HostVolumeStateUnavailable, held.State)
	still, _, err := admin().HostVolumes().ListClaims(&api.HostVolumeClaimListRequest{JobID: jobID},
		&api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	must.Len(t, 1, still)
	must.Eq(t, claim.VolumeID, still[0].VolumeID)

	// --- the node returns and the job is placed on its volume ---
	agentctl(t, svc, "start")
	waitAgentUp(t, svc)
	eventually(t, failureTimeout, func() error {
		for _, a := range allocsOf(t, "default", jobID) {
			if a.ID != first.ID && a.ClientStatus == api.AllocClientStatusRunning {
				if a.NodeID != home {
					return fmt.Errorf("replacement %s is on %s, want %s", a.ID, a.NodeID, home)
				}
				return nil
			}
		}
		return fmt.Errorf("no replacement of %s is running", first.ID)
	})
	waitVolumeReady(t, admin(), "default", claim.VolumeID)
	again, _, err := admin().HostVolumes().ListClaims(&api.HostVolumeClaimListRequest{JobID: jobID},
		&api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	must.Len(t, 1, again)
	must.Eq(t, claim.VolumeID, again[0].VolumeID)
}

// -------------------------------------------------------------------------
// WAITING WRITER
// -------------------------------------------------------------------------

// TestHostVolumes_WaitingWriterPlaced proves a job that asks for the single
// writer of a volume waits while another job holds it, the scheduler says why,
// and when the holder's job is stopped the waiting job is placed on the same
// node without any further action.
func TestHostVolumes_WaitingWriterPlaced(t *testing.T) {
	node := clientNodes(t)[1]
	name := "it-writer-" + unique()
	vol := newVolume("default", name, node.ID)
	vol.RequestedCapabilities = []*api.HostVolumeCapability{{
		AttachmentMode: api.HostVolumeAttachmentModeFilesystem,
		AccessMode:     api.HostVolumeAccessModeSingleNodeSingleWriter,
	}}
	createVolumeFrom(t, admin(), vol)
	single := map[string]string{"access_mode": string(api.HostVolumeAccessModeSingleNodeSingleWriter)}

	holder := volumeJob(t, "it-holder-"+unique(), name, "exec sleep 1000000", single)
	runningAllocs(t, admin(), holder, 1)

	waiter := volumeJob(t, "it-waiter-"+unique(), name, "exec sleep 1000000", single)
	eventually(t, jobTimeout, func() error {
		if reasons := failedReasons(t, "default", waiter); !hasReason(reasons, reasonNoFreeWriter) {
			return fmt.Errorf("reasons so far: %v", reasons)
		}
		return nil
	})
	must.Len(t, 0, allocsOf(t, "default", waiter), must.Sprint("the waiting job was placed beside the writer"))

	_, _, err := admin().Jobs().Deregister(holder, false, nil)
	must.NoError(t, err)
	waitAllocsStopped(t, "default", holder)

	placed := runningAllocs(t, admin(), waiter, 1)
	must.Eq(t, node.ID, placed[0].NodeID)
}
