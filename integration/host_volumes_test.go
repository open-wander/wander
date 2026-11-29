// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Dynamic Host Volume Tests
//
// Project: Wander
//
// Dynamic host volumes end to end on a real 3-server, 3-client cluster: the
// built-in mkdir plugin creating and deleting directories on the clients, a
// registered directory, jobs that write and read through exec mounts, sticky
// claims across a reschedule, namespace and ACL isolation, a client restart, a
// leader change during a plugin delete, a down node and force, and the
// difference between delete and deregister on disk. Every name and ID is
// synthetic.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

const (
	// mkdirPlugin is the plugin built into every client.
	mkdirPlugin = "mkdir"

	// volumesRoot is host_volumes_dir in config/client.hcl.
	volumesRoot = "/var/lib/wander/host_volumes/"

	// volumeTimeout bounds a volume operation the cluster finishes by itself.
	volumeTimeout = time.Minute

	// failureTimeout bounds what needs a heartbeat to lapse or a leader to be
	// elected.
	failureTimeout = 3 * time.Minute

	// Fixed texts of the server's refusals, from nomad/host_volume_delete.go.
	errTextClaimed  = "volume has a task group claim; delete the claim first"
	errTextInUse    = "volume in use"
	errTextForce    = "force is only for a down, disconnected or unknown node"
	errTextNeedsFor = "force is needed to remove the volume"
	errTextUseDel   = "volume was created by a plugin, use delete"
	errTextUseDereg = "volume was registered, use deregister"
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// admin returns the management client every test runs as unless it says
// otherwise.
func admin() *api.Client { return servers["wander-server-1"] }

// unique returns a lower-case suffix for names and IDs, so a leftover from an
// earlier run cannot collide with this one.
func unique() string { return strconv.FormatInt(time.Now().UnixNano(), 36) }

// clientNode is a Wander client and the compose service it runs in.
type clientNode struct {
	ID      string
	Service string
}

// clientNodes returns the three ready clients ordered by service name. A node's
// name is its container's hostname, which is the compose service name.
func clientNodes(t *testing.T) []clientNode {
	t.Helper()
	var nodes []clientNode
	eventually(t, formationTimeout, func() error {
		list, _, err := admin().Nodes().List(nil)
		if err != nil {
			return err
		}
		nodes = nil
		for _, n := range list {
			if n.Status == api.NodeStatusReady && n.SchedulingEligibility == api.NodeSchedulingEligible {
				nodes = append(nodes, clientNode{ID: n.ID, Service: n.Name})
			}
		}
		if len(nodes) != 3 {
			return fmt.Errorf("%d ready clients, want 3", len(nodes))
		}
		return nil
	})
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Service < nodes[j].Service })
	return nodes
}

// newVolume returns a create or register request body for a volume that can be
// mounted for writing or, by a second job, read only.
func newVolume(ns, name, nodeID string) *api.HostVolume {
	fs := api.HostVolumeAttachmentModeFilesystem
	return &api.HostVolume{
		Name:      name,
		Namespace: ns,
		Type:      "host",
		NodeID:    nodeID,
		RequestedCapabilities: []*api.HostVolumeCapability{
			{AttachmentMode: fs, AccessMode: api.HostVolumeAccessModeSingleNodeWriter},
			{AttachmentMode: fs, AccessMode: api.HostVolumeAccessModeSingleNodeReader},
		},
	}
}

// createVolume creates a volume with the mkdir plugin through client, waits for
// it to be ready, and removes it in t.Cleanup.
func createVolume(t *testing.T, client *api.Client, ns, name, nodeID string) *api.HostVolume {
	t.Helper()
	return createVolumeFrom(t, client, newVolume(ns, name, nodeID))
}

// createVolumeFrom is createVolume for a request body the test built, for
// example with other capabilities.
func createVolumeFrom(t *testing.T, client *api.Client, vol *api.HostVolume) *api.HostVolume {
	t.Helper()
	resp := createRaw(t, client, vol)
	return waitVolumeReady(t, client, vol.Namespace, resp.ID)
}

// createRaw sends the create request with the mkdir plugin and returns the
// reply without waiting for the volume to be ready, so a test can read the
// outcome of a create that fails. The record is removed in t.Cleanup.
func createRaw(t *testing.T, client *api.Client, vol *api.HostVolume) *api.HostVolume {
	t.Helper()
	vol.PluginID = mkdirPlugin
	resp, _, err := client.HostVolumes().Create(&api.HostVolumeCreateRequest{Volume: vol},
		&api.WriteOptions{Namespace: vol.Namespace})
	must.NoError(t, err)
	t.Cleanup(func() { removeVolume(t, vol.Namespace, resp.Volume.ID, false) })
	return resp.Volume
}

// registerVolume registers the existing directory path on a node and removes
// the record in t.Cleanup. The directory is left alone.
func registerVolume(t *testing.T, ns, name, nodeID, path string) *api.HostVolume {
	t.Helper()
	vol := newVolume(ns, name, nodeID)
	vol.HostPath = path
	resp, _, err := admin().HostVolumes().Register(&api.HostVolumeRegisterRequest{Volume: vol},
		&api.WriteOptions{Namespace: ns})
	must.NoError(t, err)
	t.Cleanup(func() { removeVolume(t, ns, resp.Volume.ID, true) })
	return waitVolumeReady(t, admin(), ns, resp.Volume.ID)
}

// waitVolumeReady waits until the volume's state is ready and returns it.
func waitVolumeReady(t *testing.T, client *api.Client, ns, id string) *api.HostVolume {
	t.Helper()
	var vol *api.HostVolume
	eventually(t, volumeTimeout, func() error {
		v, _, err := client.HostVolumes().Info(id, &api.QueryOptions{Namespace: ns})
		if err != nil {
			return err
		}
		if v.State != api.HostVolumeStateReady {
			return fmt.Errorf("volume %s is %q (%s), want ready", id, v.State, v.StatusDescription)
		}
		vol = v
		return nil
	})
	return vol
}

// removeVolume deletes (or deregisters) a volume at the end of a test: it
// drops the volume's claims, then retries the removal until the allocs that
// held it are gone. A volume that is already removed is not an error.
func removeVolume(t *testing.T, ns, id string, deregister bool) {
	t.Helper()
	err := settle(2*time.Minute, func() error {
		claims, _, err := admin().HostVolumes().ListClaims(&api.HostVolumeClaimListRequest{},
			&api.QueryOptions{Namespace: ns})
		if err != nil {
			return err
		}
		for _, c := range claims {
			if c.VolumeID == id {
				if _, err := admin().HostVolumes().DeleteClaim(c.ID, &api.WriteOptions{Namespace: ns}); err != nil {
					return err
				}
			}
		}
		remove := admin().HostVolumes().Delete
		if deregister {
			remove = admin().HostVolumes().Deregister
		}
		_, err = remove(id, false, &api.WriteOptions{Namespace: ns})
		if httpStatus(err) == 404 {
			return nil
		}
		return err
	})
	if err != nil {
		t.Logf("remove volume %s: %v", id, err)
	}
}

// volumeGone reports whether the server holds no record of the volume.
func volumeGone(ns, id string) error {
	_, _, err := admin().HostVolumes().Info(id, &api.QueryOptions{Namespace: ns})
	if httpStatus(err) == 404 {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("volume %s still has a record", id)
}

// advertised returns what the node says about a volume name, or nil.
func advertised(nodeID, name string) (*api.HostVolumeInfo, error) {
	node, _, err := admin().Nodes().Info(nodeID, nil)
	if err != nil {
		return nil, err
	}
	return node.HostVolumes[name], nil
}

// dirExists reports whether path is a directory in svc's container.
func dirExists(t *testing.T, svc, path string) bool {
	t.Helper()
	_, code, err := execIn(svc, "test", "-d", path)
	must.NoError(t, err)
	return code == 0
}

// volumeJob runs jobs/host-volume.wander.hcl as jobID, mounting the volume
// named source at /data with script as the task's shell script.
func volumeJob(t *testing.T, jobID, source, script string, extra map[string]string) string {
	t.Helper()
	vars := map[string]string{"source": source, "script": script}
	for k, v := range extra {
		vars[k] = v
	}
	return runJobAs(t, admin(), "host-volume", jobID, "", vars)
}

// waitAllocsStopped waits until every alloc of the job is terminal.
func waitAllocsStopped(t *testing.T, ns, jobID string) {
	t.Helper()
	eventually(t, jobTimeout, func() error {
		allocs, _, err := admin().Jobs().Allocations(jobID, true, &api.QueryOptions{Namespace: ns})
		if err != nil {
			return err
		}
		for _, a := range allocs {
			switch a.ClientStatus {
			case api.AllocClientStatusComplete, api.AllocClientStatusFailed, api.AllocClientStatusLost:
			default:
				return fmt.Errorf("alloc %s of %s is %s", a.ID, jobID, a.ClientStatus)
			}
		}
		return nil
	})
}

// serviceOfLeader returns the compose service of the current leader, as seen
// from client.
func serviceOfLeader(client *api.Client) (string, error) {
	addr, err := client.Status().Leader()
	if err != nil {
		return "", err
	}
	host, _, _ := strings.Cut(addr, ":")
	octets := strings.Split(host, ".")
	last, err := strconv.Atoi(octets[len(octets)-1])
	if err != nil || last < 31 || last > 33 {
		return "", fmt.Errorf("leader %q is not a Wander server", addr)
	}
	return fmt.Sprintf("wander-server-%d", last-30), nil
}

// pluginDeleteCount returns how many plugin delete operations the client in svc
// has run since it started, from its cumulative Prometheus counter. The
// in-memory sink resets every interval, so only this counter can be compared
// before and after.
func pluginDeleteCount(t *testing.T, svc string) float64 {
	t.Helper()
	out := mustExec(t, svc, "curl", "-sf", "http://127.0.0.1:4646/v1/metrics?format=prometheus")
	var total float64
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "#") ||
			!strings.Contains(line, "client_host_volume_plugin_operation{") ||
			!strings.Contains(line, `operation="delete"`) {
			continue
		}
		fields := strings.Fields(line)
		v, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		must.NoError(t, err)
		total += v
	}
	return total
}

// waitClusterWhole waits for three voters, a healthy autopilot and three ready
// clients, which is what the other tests start from.
func waitClusterWhole(t *testing.T) {
	t.Helper()
	eventually(t, failureTimeout, func() error {
		cfg, err := admin().Operator().RaftGetConfiguration(nil)
		if err != nil {
			return err
		}
		voters := 0
		for _, s := range cfg.Servers {
			if s.Voter {
				voters++
			}
		}
		if voters != 3 {
			return fmt.Errorf("%d voters, want 3", voters)
		}
		health, _, err := admin().Operator().AutopilotServerHealth(nil)
		if err != nil {
			return err
		}
		if !health.Healthy {
			return errors.New("autopilot is not healthy")
		}
		return nil
	})
	clientNodes(t)
}

// waitAgentUp waits until the agent in svc answers on its HTTP port with a
// leader, so an agent that was stopped or restarted is back.
func waitAgentUp(t *testing.T, svc string) {
	t.Helper()
	eventually(t, failureTimeout, func() error {
		out, code, err := execIn(svc, "curl", "-sf", "http://127.0.0.1:4646/v1/status/leader")
		if err != nil {
			return err
		}
		if code != 0 || !strings.Contains(out, ":4647") {
			return fmt.Errorf("agent in %s is not up", svc)
		}
		return nil
	})
}

// restoreAgent starts the agent in svc if a test stopped it and waits for the
// cluster to be whole again. It is the t.Cleanup of every failure test, so the
// tests after it, and the formation tests whatever the order, find 3 voters and
// 3 ready clients.
func restoreAgent(t *testing.T, svc string) {
	t.Helper()
	out, code, err := execIn(svc, "agentctl", "start")
	if err != nil || code != 0 {
		t.Logf("agentctl start in %s: %v %d %s", svc, err, code, out)
	}
	if err := settle(failureTimeout, func() error {
		_, code, err := execIn(svc, "curl", "-sf", "http://127.0.0.1:4646/v1/status/leader")
		if err != nil || code != 0 {
			return fmt.Errorf("agent in %s is not up", svc)
		}
		return nil
	}); err != nil {
		t.Errorf("restore %s: %v", svc, err)
		return
	}
	waitClusterWhole(t)
}

// -------------------------------------------------------------------------
// PLUGIN CREATE AND DELETE
// -------------------------------------------------------------------------

// TestHostVolumes_PluginCreateDelete proves the mkdir plugin creates the
// directory on the chosen client, the node advertises the volume, and a delete
// removes the directory, the record and the advertisement.
func TestHostVolumes_PluginCreateDelete(t *testing.T) {
	node := clientNodes(t)[0]
	name := "it-create-" + unique()

	vol := createVolume(t, admin(), "default", name, node.ID)
	must.Eq(t, node.ID, vol.NodeID)
	must.Eq(t, mkdirPlugin, vol.PluginID)
	must.Eq(t, api.HostVolumeOriginPluginCreated, vol.Origin)
	must.True(t, strings.HasPrefix(vol.HostPath, volumesRoot), must.Sprintf("host path %q", vol.HostPath))
	must.True(t, dirExists(t, node.Service, vol.HostPath))

	eventually(t, volumeTimeout, func() error {
		info, err := advertised(node.ID, name)
		if err != nil {
			return err
		}
		if info == nil || info.ID != vol.ID || info.Path != vol.HostPath {
			return fmt.Errorf("node advertises %+v, want volume %s at %s", info, vol.ID, vol.HostPath)
		}
		return nil
	})

	_, err := admin().HostVolumes().Delete(vol.ID, false, &api.WriteOptions{Namespace: "default"})
	must.NoError(t, err)
	must.NoError(t, volumeGone("default", vol.ID))
	must.False(t, dirExists(t, node.Service, vol.HostPath))
	eventually(t, volumeTimeout, func() error {
		info, err := advertised(node.ID, name)
		if err != nil {
			return err
		}
		if info != nil {
			return fmt.Errorf("node still advertises %s", name)
		}
		return nil
	})
}

// -------------------------------------------------------------------------
// REGISTER
// -------------------------------------------------------------------------

// TestHostVolumes_Register proves a directory made by hand is recorded as it
// is: the volume becomes ready on its node and the marker already in the
// directory is untouched.
func TestHostVolumes_Register(t *testing.T) {
	node := clientNodes(t)[0]
	name := "it-register-" + unique()
	path := "/srv/" + name
	mustExec(t, node.Service, "sh", "-c", fmt.Sprintf("mkdir -p %s && echo kept-marker > %s/marker", path, path))
	t.Cleanup(func() { execIn(node.Service, "rm", "-rf", path) })

	vol := registerVolume(t, "default", name, node.ID, path)
	must.Eq(t, api.HostVolumeOriginRegistered, vol.Origin)
	must.Eq(t, path, vol.HostPath)
	must.Eq(t, "kept-marker", mustExec(t, node.Service, "cat", path+"/marker"))

	eventually(t, volumeTimeout, func() error {
		info, err := advertised(node.ID, name)
		if err != nil {
			return err
		}
		if info == nil || info.Path != path {
			return fmt.Errorf("node advertises %+v, want %s", info, path)
		}
		return nil
	})
}

// -------------------------------------------------------------------------
// JOB WRITES AND READS
// -------------------------------------------------------------------------

// TestHostVolumes_JobWritesThenReads proves an exec task writes into the
// volume, the data outlives the task, and a later job mounting the volume read
// only reads it back and cannot write to it.
func TestHostVolumes_JobWritesThenReads(t *testing.T) {
	node := clientNodes(t)[0]
	name := "it-data-" + unique()
	marker := "marker-" + unique()
	vol := createVolume(t, admin(), "default", name, node.ID)

	writer := volumeJob(t, "it-writer-"+unique(), name,
		fmt.Sprintf("echo %s > /data/marker; exec sleep 1000000", marker), nil)
	allocs := runningAllocs(t, admin(), writer, 1)
	must.Eq(t, node.ID, allocs[0].NodeID)
	must.Eq(t, marker, mustExec(t, node.Service, "cat", vol.HostPath+"/marker"))

	_, _, err := admin().Jobs().Deregister(writer, false, nil)
	must.NoError(t, err)
	waitAllocsStopped(t, "default", writer)

	// --- the reader copies the data out, then tries to write into the mount ---
	script := "cp /data/marker /local/seen; " +
		"if echo x > /data/forbidden 2>/dev/null; then echo wrote > /local/ro; else echo refused > /local/ro; fi; " +
		"exec sleep 1000000"
	reader := volumeJob(t, "it-reader-"+unique(), name, script,
		map[string]string{"read_only": "true", "access_mode": "single-node-reader-only"})
	allocs = runningAllocs(t, admin(), reader, 1)
	for file, want := range map[string]string{"run/local/seen": marker, "run/local/ro": "refused"} {
		eventually(t, volumeTimeout, func() error {
			got, err := allocFile(admin(), allocs[0].ID, file)
			if err != nil {
				return err
			}
			if strings.TrimSpace(got) != want {
				return fmt.Errorf("%s is %q, want %q", file, got, want)
			}
			return nil
		})
	}
	_, code, err := execIn(node.Service, "test", "-e", vol.HostPath+"/forbidden")
	must.NoError(t, err)
	must.Eq(t, 1, code, must.Sprint("the read-only mount let the task create a file"))
}

// -------------------------------------------------------------------------
// STICKY CLAIMS
// -------------------------------------------------------------------------

// stickyStops is how many times TestHostVolumes_StickyClaim stops the
// allocation. Every client holds a volume of the same name, so a scheduler that
// ignored the claim would pick the claimed node by chance at most one time in
// three per stop, and would pass every stop at most (1/3)^5 of the time.
const stickyStops = 5

// TestHostVolumes_StickyClaim proves a sticky group keeps its volume across
// reschedules, with a volume of the same name on every client so the choice is
// real, and that the claim, not the allocation, blocks the delete until it is
// deleted.
func TestHostVolumes_StickyClaim(t *testing.T) {
	name := "it-sticky-" + unique()
	for _, node := range clientNodes(t) {
		createVolume(t, admin(), "default", name, node.ID)
	}
	// onlyClaim returns the one claim of the job, failing the test when there
	// is none or more than one.
	onlyClaim := func(jobID string) *api.HostVolumeClaim {
		t.Helper()
		claims, _, err := admin().HostVolumes().ListClaims(&api.HostVolumeClaimListRequest{JobID: jobID},
			&api.QueryOptions{Namespace: "default"})
		must.NoError(t, err)
		must.Len(t, 1, claims, must.Sprintf("claims of %s", jobID))
		return claims[0]
	}

	jobID := "it-sticky-" + unique()
	volumeJob(t, jobID, name, "exec sleep 1000000", map[string]string{"sticky": "true"})
	alloc := runningAllocs(t, admin(), jobID, 1)[0]
	claim := onlyClaim(jobID)
	must.Eq(t, name, claim.VolumeName)
	claimedNode := nodeOfVolume(t, claim.VolumeID)
	must.Eq(t, claimedNode, alloc.NodeID)

	// --- the volume is in use while the alloc runs ---
	_, err := admin().HostVolumes().Delete(claim.VolumeID, false, &api.WriteOptions{Namespace: "default"})
	must.Eq(t, 409, httpStatus(err))
	must.StrContains(t, err.Error(), errTextInUse)

	// --- each replacement lands on the same node with the same volume ---
	for stop := 1; stop <= stickyStops; stop++ {
		_, err := admin().Allocations().Stop(&api.Allocation{ID: alloc.ID}, nil)
		must.NoError(t, err)
		prev := alloc.ID
		eventually(t, jobTimeout, func() error {
			allocs, _, err := admin().Jobs().Allocations(jobID, false, nil)
			if err != nil {
				return err
			}
			for _, a := range allocs {
				if a.ID != prev && a.ClientStatus == api.AllocClientStatusRunning {
					alloc = a
					return nil
				}
			}
			return fmt.Errorf("no replacement for %s is running", prev)
		})
		must.Eq(t, claim.VolumeID, onlyClaim(jobID).VolumeID, must.Sprintf("claim after stop %d", stop))
		must.Eq(t, claimedNode, alloc.NodeID, must.Sprintf("node after stop %d", stop))
	}

	// --- with the job stopped, the claim alone blocks the delete ---
	_, _, err = admin().Jobs().Deregister(jobID, false, nil)
	must.NoError(t, err)
	waitAllocsStopped(t, "default", jobID)
	_, err = admin().HostVolumes().Delete(claim.VolumeID, false, &api.WriteOptions{Namespace: "default"})
	must.Eq(t, 409, httpStatus(err))
	must.StrContains(t, err.Error(), errTextClaimed)
	_, _, err = admin().HostVolumes().Info(claim.VolumeID, &api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)

	// --- deleting the claim lets the delete through ---
	_, err = admin().HostVolumes().DeleteClaim(claim.ID, &api.WriteOptions{Namespace: "default"})
	must.NoError(t, err)
	vol, _, err := admin().HostVolumes().Info(claim.VolumeID, &api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	_, err = admin().HostVolumes().Delete(claim.VolumeID, false, &api.WriteOptions{Namespace: "default"})
	must.NoError(t, err)
	must.NoError(t, volumeGone("default", claim.VolumeID))
	must.False(t, dirExists(t, serviceOfNode(t, vol.NodeID), vol.HostPath))
}

// nodeOfVolume returns the node ID of a volume.
func nodeOfVolume(t *testing.T, id string) string {
	t.Helper()
	vol, _, err := admin().HostVolumes().Info(id, &api.QueryOptions{Namespace: "default"})
	must.NoError(t, err)
	return vol.NodeID
}

// serviceOfNode returns the compose service of a client node.
func serviceOfNode(t *testing.T, nodeID string) string {
	t.Helper()
	for _, n := range clientNodes(t) {
		if n.ID == nodeID {
			return n.Service
		}
	}
	t.Fatalf("no client node %s", nodeID)
	return ""
}

// -------------------------------------------------------------------------
// NAMESPACE AND ACL ISOLATION
// -------------------------------------------------------------------------

// aclClient creates a policy with rules and a token that holds it, and returns
// a client that sends the token. Both are removed in t.Cleanup.
func aclClient(t *testing.T, policy, rules string) *api.Client {
	t.Helper()
	_, err := admin().ACLPolicies().Upsert(&api.ACLPolicy{Name: policy, Rules: rules}, nil)
	must.NoError(t, err)
	t.Cleanup(func() {
		if _, err := admin().ACLPolicies().Delete(policy, nil); err != nil {
			t.Logf("delete policy %s: %v", policy, err)
		}
	})
	token, _, err := admin().ACLTokens().Create(&api.ACLToken{
		Name: policy, Type: "client", Policies: []string{policy},
	}, nil)
	must.NoError(t, err)
	t.Cleanup(func() {
		if _, err := admin().ACLTokens().Delete(token.AccessorID, nil); err != nil {
			t.Logf("delete token %s: %v", policy, err)
		}
	})
	client, err := newClient(serverAddrs["wander-server-1"], token.SecretID)
	must.NoError(t, err)
	return client
}

// TestHostVolumes_NamespaceACL proves a volume is visible and writable only
// with a token for its namespace, that another namespace cannot see it by ID,
// and that a job in another namespace is not placed on it.
func TestHostVolumes_NamespaceACL(t *testing.T) {
	node := clientNodes(t)[0]
	sfx := unique()
	nsA, nsB := "it-a-"+sfx, "it-b-"+sfx
	for _, ns := range []string{nsA, nsB} {
		_, err := admin().Namespaces().Register(&api.Namespace{Name: ns}, nil)
		must.NoError(t, err)
		t.Cleanup(func() {
			if _, err := admin().Namespaces().Delete(ns, nil); err != nil {
				t.Logf("delete namespace %s: %v", ns, err)
			}
		})
	}
	writerA := aclClient(t, "it-writer-a-"+sfx, fmt.Sprintf(`namespace %q { capabilities = ["host-volume-write"] }`, nsA))
	readerA := aclClient(t, "it-reader-a-"+sfx, fmt.Sprintf(`namespace %q { capabilities = ["host-volume-read"] }`, nsA))
	writerB := aclClient(t, "it-writer-b-"+sfx, fmt.Sprintf(`namespace %q { capabilities = ["host-volume-write"] }`, nsB))
	anonymous, err := newClient(serverAddrs["wander-server-1"], "")
	must.NoError(t, err)

	name := "it-acl-" + sfx
	vol := createVolume(t, writerA, nsA, name, node.ID)
	must.Eq(t, nsA, vol.Namespace)

	inA := &api.QueryOptions{Namespace: nsA}
	inB := &api.QueryOptions{Namespace: nsB}

	t.Run("read_token_reads_but_cannot_write", func(t *testing.T) {
		got, _, err := readerA.HostVolumes().Info(vol.ID, inA)
		must.NoError(t, err)
		must.Eq(t, vol.ID, got.ID)

		denied := newVolume(nsA, name+"-ro", node.ID)
		denied.PluginID = mkdirPlugin
		_, _, err = readerA.HostVolumes().Create(&api.HostVolumeCreateRequest{Volume: denied},
			&api.WriteOptions{Namespace: nsA})
		must.Eq(t, 403, httpStatus(err))

		_, err = readerA.HostVolumes().Delete(vol.ID, false, &api.WriteOptions{Namespace: nsA})
		must.Eq(t, 403, httpStatus(err))
		must.NoError(t, volumeExists(nsA, vol.ID))
	})

	t.Run("token_of_another_namespace_is_refused", func(t *testing.T) {
		_, _, err := writerB.HostVolumes().Info(vol.ID, inA)
		must.Eq(t, 403, httpStatus(err))
		_, _, err = writerB.HostVolumes().List(&api.HostVolumeListRequest{}, inA)
		must.Eq(t, 403, httpStatus(err))
		_, err = writerB.HostVolumes().Delete(vol.ID, false, &api.WriteOptions{Namespace: nsA})
		must.Eq(t, 403, httpStatus(err))
	})

	t.Run("no_token_is_refused", func(t *testing.T) {
		_, _, err := anonymous.HostVolumes().List(&api.HostVolumeListRequest{}, inA)
		must.Eq(t, 403, httpStatus(err))
		_, _, err = anonymous.HostVolumes().Info(vol.ID, inA)
		must.Eq(t, 403, httpStatus(err))
	})

	t.Run("other_namespace_does_not_see_the_volume", func(t *testing.T) {
		_, _, err := admin().HostVolumes().Info(vol.ID, inB)
		must.Eq(t, 404, httpStatus(err))
		list, _, err := writerB.HostVolumes().List(&api.HostVolumeListRequest{}, inB)
		must.NoError(t, err)
		must.SliceEmpty(t, list)
		list, _, err = writerA.HostVolumes().List(&api.HostVolumeListRequest{}, inA)
		must.NoError(t, err)
		must.Len(t, 1, list)
	})

	t.Run("job_in_other_namespace_is_not_placed", func(t *testing.T) {
		script := "exec sleep 1000000"
		vars := map[string]string{"source": name, "script": script}

		blocked := runJobAs(t, admin(), "host-volume", "it-blocked-"+sfx, nsB, vars)
		eventually(t, jobTimeout, func() error {
			evals, _, err := admin().Jobs().Evaluations(blocked, inB)
			if err != nil {
				return err
			}
			for _, e := range evals {
				if e.FailedTGAllocs["app"] != nil {
					return nil
				}
			}
			return errors.New("no evaluation reports a placement failure for the group")
		})
		allocs, _, err := admin().Jobs().Allocations(blocked, true, inB)
		must.NoError(t, err)
		must.SliceEmpty(t, allocs)

		// --- the same job in the volume's namespace runs, so the namespace
		// was the only difference ---
		placed := runJobAs(t, admin(), "host-volume", "it-placed-"+sfx, nsA, vars)
		allocs = runningAllocsIn(t, admin(), nsA, placed, 1)
		must.Eq(t, node.ID, allocs[0].NodeID)
	})
}

// volumeExists returns an error if the volume has no record, for a test that
// expects it to still be there.
func volumeExists(ns, id string) error {
	_, _, err := admin().HostVolumes().Info(id, &api.QueryOptions{Namespace: ns})
	return err
}

// -------------------------------------------------------------------------
// CLIENT RESTART
// -------------------------------------------------------------------------

// TestHostVolumes_ClientRestart proves a restarted client advertises its
// volume again, the record stays ready, the data is intact and the alloc that
// uses the volume is still the same alloc and runs.
func TestHostVolumes_ClientRestart(t *testing.T) {
	node := clientNodes(t)[1]
	name := "it-restart-" + unique()
	vol := createVolume(t, admin(), "default", name, node.ID)
	mustExec(t, node.Service, "sh", "-c", "echo kept > "+vol.HostPath+"/marker")

	jobID := volumeJob(t, "it-restart-"+unique(), name, "exec sleep 1000000", nil)
	alloc := runningAllocs(t, admin(), jobID, 1)[0]

	t.Cleanup(func() { restoreAgent(t, node.Service) })
	agentctl(t, node.Service, "restart")
	waitAgentUp(t, node.Service)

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
// LEADER FAILOVER DURING A PLUGIN DELETE
// -------------------------------------------------------------------------

// TestHostVolumes_LeaderFailoverDuringDelete proves a delete that is running
// when the leader stops finishes and the plugin delete runs once. The volume
// holds 200000 empty files, so the plugin needs seconds to remove it. The delete
// is sent to a follower, and the leader is stopped once the volume reads
// deleting with its directory still on the node, which is a delete in flight.
// The first call may succeed or fail, and the test accepts both. What it asserts
// is that the record and the directory are gone and the client ran exactly one
// plugin delete.
func TestHostVolumes_LeaderFailoverDuringDelete(t *testing.T) {
	node := clientNodes(t)[0]
	vol := createVolume(t, admin(), "default", "it-failover-"+unique(), node.ID)
	mustExec(t, node.Service, "sh", "-c",
		fmt.Sprintf("mkdir %s/files && cd %s/files && seq 1 200000 | xargs -n 2000 touch", vol.HostPath, vol.HostPath))
	before := pluginDeleteCount(t, node.Service)

	leader, err := serviceOfLeader(admin())
	must.NoError(t, err)
	var follower, survivor string
	for _, name := range serverNames {
		switch {
		case name == leader:
		case follower == "":
			follower = name
		default:
			survivor = name
		}
	}
	oldLeaderAddr, err := servers[follower].Status().Leader()
	must.NoError(t, err)

	t.Cleanup(func() { restoreAgent(t, leader) })

	started := make(chan struct{})
	first := make(chan error, 1)
	go func(c *api.Client, id string) {
		close(started)
		_, err := c.HostVolumes().Delete(id, false, &api.WriteOptions{Namespace: "default"})
		first <- err
	}(servers[follower], vol.ID)
	<-started

	// --- wait for the delete to be in flight, polling faster than the
	// plugin can finish ---
	inFlight := false
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		v, _, err := servers[follower].HostVolumes().Info(vol.ID, &api.QueryOptions{Namespace: "default", AllowStale: true})
		if err == nil && v.State == api.HostVolumeStateDeleting && dirExists(t, node.Service, vol.HostPath) {
			inFlight = true
			break
		}
	}
	must.True(t, inFlight, must.Sprint("the delete was never seen in flight"))
	agentctl(t, leader, "stop")

	// --- a new leader is elected among the two that are left ---
	eventually(t, failureTimeout, func() error {
		addr, err := servers[survivor].Status().Leader()
		if err != nil {
			return err
		}
		if addr == "" || addr == oldLeaderAddr {
			return fmt.Errorf("leader is %q", addr)
		}
		return nil
	})

	select {
	case err := <-first:
		t.Logf("first delete call: %v", err)
	case <-time.After(failureTimeout):
		t.Fatal("the first delete call did not return")
	}

	// --- the record goes. If the first call died before it marked the volume
	// deleting, nothing ever started, so the delete is sent again ---
	resent := false
	eventually(t, failureTimeout, func() error {
		v, _, err := servers[survivor].HostVolumes().Info(vol.ID, &api.QueryOptions{Namespace: "default", AllowStale: false})
		if httpStatus(err) == 404 {
			return nil
		}
		if err != nil {
			return err
		}
		if v.State == api.HostVolumeStateReady && !resent {
			resent = true
			if _, err := servers[survivor].HostVolumes().Delete(vol.ID, false, &api.WriteOptions{Namespace: "default"}); err != nil {
				return err
			}
		}
		return fmt.Errorf("volume is %s", v.State)
	})
	t.Logf("delete sent again after the failover: %t", resent)

	must.False(t, dirExists(t, node.Service, vol.HostPath))
	must.Eq(t, before+1, pluginDeleteCount(t, node.Service))
}

// -------------------------------------------------------------------------
// NODE DOWN AND FORCE
// -------------------------------------------------------------------------

// TestHostVolumes_NodeDownForceDelete proves force is refused while the node
// is ready, a delete without force is refused while it is down, force removes
// the record of a down node, and the directory that is left on the node when it
// returns is reported as an orphan and removed through the orphan API.
func TestHostVolumes_NodeDownForceDelete(t *testing.T) {
	node := clientNodes(t)[2]
	vol := createVolume(t, admin(), "default", "it-down-"+unique(), node.ID)
	w := &api.WriteOptions{Namespace: "default"}

	_, err := admin().HostVolumes().Delete(vol.ID, true, w)
	must.Eq(t, 400, httpStatus(err))
	must.StrContains(t, err.Error(), errTextForce)
	must.NoError(t, volumeExists("default", vol.ID))

	t.Cleanup(func() { restoreAgent(t, node.Service) })
	agentctl(t, node.Service, "stop")
	eventually(t, failureTimeout, func() error {
		n, _, err := admin().Nodes().Info(node.ID, nil)
		if err != nil {
			return err
		}
		if n.Status != api.NodeStatusDown {
			return fmt.Errorf("node is %s", n.Status)
		}
		return nil
	})

	_, err = admin().HostVolumes().Delete(vol.ID, false, w)
	must.Eq(t, 400, httpStatus(err))
	must.StrContains(t, err.Error(), errTextNeedsFor)

	_, err = admin().HostVolumes().Delete(vol.ID, true, w)
	must.NoError(t, err)
	must.NoError(t, volumeGone("default", vol.ID))

	// --- the plugin never ran, so the directory is still on the node ---
	must.True(t, dirExists(t, node.Service, vol.HostPath))

	agentctl(t, node.Service, "start")
	waitAgentUp(t, node.Service)
	eventually(t, failureTimeout, func() error {
		orphans, _, err := admin().HostVolumes().ListOrphans(node.ID, &api.QueryOptions{Namespace: "default"})
		if err != nil {
			return err
		}
		for _, o := range orphans {
			if o.VolumeID == vol.ID {
				return nil
			}
		}
		return fmt.Errorf("%d orphans on the node, none is %s", len(orphans), vol.ID)
	})

	_, err = admin().HostVolumes().RemoveOrphan(node.ID, vol.ID, api.HostVolumeOrphanModeDelete, w)
	must.NoError(t, err)
	must.False(t, dirExists(t, node.Service, vol.HostPath))
	eventually(t, volumeTimeout, func() error {
		orphans, _, err := admin().HostVolumes().ListOrphans(node.ID, &api.QueryOptions{Namespace: "default"})
		if err != nil {
			return err
		}
		if len(orphans) != 0 {
			return fmt.Errorf("%d orphans left", len(orphans))
		}
		return nil
	})
}

// -------------------------------------------------------------------------
// DELETE VERSUS DEREGISTER
// -------------------------------------------------------------------------

// TestHostVolumes_DeleteVersusDeregister proves delete is for a volume the
// plugin created and removes its directory, deregister is for a registered
// volume and keeps the directory, and each is refused for the other kind.
func TestHostVolumes_DeleteVersusDeregister(t *testing.T) {
	node := clientNodes(t)[0]
	sfx := unique()
	w := &api.WriteOptions{Namespace: "default"}

	created := createVolume(t, admin(), "default", "it-made-"+sfx, node.ID)
	path := "/srv/it-hand-" + sfx
	mustExec(t, node.Service, "sh", "-c", fmt.Sprintf("mkdir -p %s && echo kept > %s/marker", path, path))
	t.Cleanup(func() { execIn(node.Service, "rm", "-rf", path) })
	registered := registerVolume(t, "default", "it-hand-"+sfx, node.ID, path)

	_, err := admin().HostVolumes().Deregister(created.ID, false, w)
	must.Eq(t, 400, httpStatus(err))
	must.StrContains(t, err.Error(), errTextUseDel)
	_, err = admin().HostVolumes().Delete(registered.ID, false, w)
	must.Eq(t, 400, httpStatus(err))
	must.StrContains(t, err.Error(), errTextUseDereg)
	must.True(t, dirExists(t, node.Service, created.HostPath))
	must.True(t, dirExists(t, node.Service, path))

	_, err = admin().HostVolumes().Delete(created.ID, false, w)
	must.NoError(t, err)
	must.NoError(t, volumeGone("default", created.ID))
	must.False(t, dirExists(t, node.Service, created.HostPath))

	_, err = admin().HostVolumes().Deregister(registered.ID, false, w)
	must.NoError(t, err)
	must.NoError(t, volumeGone("default", registered.ID))
	must.Eq(t, "kept", mustExec(t, node.Service, "cat", path+"/marker"))
}
