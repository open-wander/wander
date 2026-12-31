// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Rolling Upgrade Test
//
// Project: Wander
//
// The cluster starts on the published Wander 0.1.1 binary with ACLs on and jobs
// running. The servers are upgraded one at a time, then the clients, to the
// checkout's binary. Each node keeps its container, so its data directory, node
// ID and Raft identity, its Consul agent and its dockerd survive: the upgrade
// swaps the binary behind /usr/local/bin/wander and restarts the agent, as an
// operator would with a package. A step that fails stops the test, because
// every later step builds on the state it left. Every name is synthetic.
// -------------------------------------------------------------------------------

//go:build integration && upgrade

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
	// checkoutBinary is where node/Dockerfile.upgrade keeps the checkout's
	// binary.
	checkoutBinary = "/opt/wander/checkout/wander"

	// hostVolumesConfig is the file the compose overlay mounts, and
	// hostVolumesConfigDst is where the agent reads it from once a client is
	// upgraded. 0.1.1 rejects the keys it holds.
	hostVolumesConfig    = "/opt/wander/host-volumes.hcl"
	hostVolumesConfigDst = "/etc/wander/host-volumes.hcl"

	// wanderVersionTag is the serf tag a server of 0.1.2 or later gossips.
	wanderVersionTag = "wander_version"

	// mkdirAttribute is the node attribute a client sets when its mkdir plugin
	// is healthy. A 0.1.1 client has no host volume plugins.
	mkdirAttribute = "plugins.host_volume.version.mkdir"

	// versionGateError is the text of the refusal a 0.1.2 server gives while
	// a server of the region is on an earlier version, with its status 503.
	versionGateError = "dynamic host volumes need every server to run Wander 0.1.2 or later"

	// noPluginDiagnostic is what a create records when no candidate client
	// fingerprints the plugin, followed by how many candidates were filtered
	// for it: all three clients, or the one the request names.
	noPluginDiagnostic = "no_eligible_node: plugin_unhealthy="

	// upgradeTimeout bounds a node's restart, and the autopilot's 10 second
	// stabilisation, after an upgrade step.
	upgradeTimeout = 3 * time.Minute
)

// newVersion is the core version of the checkout, without its prerelease,
// read from version/version.go so that the test follows the version on the
// branch. This module does not import the root module.
var newVersion = checkoutVersion()

// checkoutVersion returns the Version that ../version/version.go sets.
func checkoutVersion() string {
	src, err := os.ReadFile(filepath.Join("..", "version", "version.go"))
	if err != nil {
		panic(fmt.Sprintf("read checkout version: %v", err))
	}
	m := regexp.MustCompile(`(?m)^\s*Version\s*=\s*"([^"]+)"`).FindSubmatch(src)
	if m == nil {
		panic("version/version.go sets no Version")
	}
	return string(m[1])
}

// -------------------------------------------------------------------------
// RUN STATE
// -------------------------------------------------------------------------

// rolling is what the test records before the first upgrade and checks after
// every step.
type rolling struct {
	nodes   []clientNode
	peers   map[string]bool              // raft peer IDs
	applied uint64                       // highest applied raft index seen
	jobs    map[string]string            // job ID to its task's name
	allocs  map[string]map[string]string // job ID to alloc ID to node ID
}

// step runs fn as a subtest and stops the whole test if it fails.
func step(t *testing.T, name string, fn func(t *testing.T)) {
	t.Helper()
	if !t.Run(name, fn) {
		t.FailNow()
	}
}

// via returns the first server, and its name, that answers a leader query,
// leaving out the servers named in except, which are stopped or restarting.
func via(t *testing.T, except ...string) (string, *api.Client) {
	t.Helper()
	for _, name := range serverNames {
		skip := false
		for _, e := range except {
			skip = skip || e == name
		}
		if skip {
			continue
		}
		if _, err := servers[name].Status().Leader(); err == nil {
			return name, servers[name]
		}
	}
	t.Fatalf("no server answers besides %v", except)
	return "", nil
}

// coreOf returns the major.minor.patch of a version, without a "v" or a
// prerelease: the checkout reports, for example, 0.2.0-dev.
func coreOf(v string) string {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	return v
}

// serverVersion returns the core version the server in svc reports in its
// agent config.
func serverVersion(svc string) (string, error) {
	self, err := servers[svc].Agent().Self()
	if err != nil {
		return "", err
	}
	info, ok := self.Config["Version"].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("agent config of %s has no Version: %v", svc, self.Config["Version"])
	}
	return coreOf(fmt.Sprint(info["Version"])), nil
}

// clientVersion returns the core version the client in svc reports. Clients
// have ACLs off, so the container's own curl reads it.
func clientVersion(svc string) (string, error) {
	out, code, err := execIn(svc, "sh", "-c",
		"curl -sf http://127.0.0.1:4646/v1/agent/self | jq -r .config.Version.Version")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("agent/self in %s failed: %s", svc, out)
	}
	return coreOf(out), nil
}

// upgradeNode points the node's binary at the checkout's and restarts its
// agent. The container is kept, and so is /var/lib/wander.
func upgradeNode(t *testing.T, svc string) {
	t.Helper()
	mustExec(t, svc, "ln", "-sfn", checkoutBinary, "/usr/local/bin/wander")
	agentctl(t, svc, "restart")
}

// upgradeServer upgrades the server in svc, waits until the others see it alive
// on the new version, and checks Raft and the running allocs.
func (r *rolling) upgradeServer(t *testing.T, svc string) {
	t.Helper()
	upgradeNode(t, svc)
	waitAgentUp(t, svc)
	_, client := via(t, svc)
	eventually(t, upgradeTimeout, func() error {
		tag, alive, err := memberTag(client, svc, wanderVersionTag)
		if err != nil {
			return err
		}
		if !alive || coreOf(tag) != newVersion {
			return fmt.Errorf("%s is alive=%t with %s=%q", svc, alive, wanderVersionTag, tag)
		}
		v, err := serverVersion(svc)
		if err != nil {
			return err
		}
		if v != newVersion {
			return fmt.Errorf("%s reports %s", svc, v)
		}
		return nil
	})
	r.checkRaft(t, serverNames...)
	r.checkAllocs(t, client)
}

// takeLeadershipFrom makes another server lead if svc does, by stopping svc
// until client sees a new leader, and leaves svc alive.
func takeLeadershipFrom(t *testing.T, svc string, client *api.Client) {
	t.Helper()
	current, err := serviceOfLeader(client)
	must.NoError(t, err)
	if current == svc {
		agentctl(t, svc, "stop")
		waitLeaderNot(t, svc, client)
		agentctl(t, svc, "start")
		waitAgentUp(t, svc)
	}
	eventually(t, upgradeTimeout, func() error {
		_, alive, err := memberTag(client, svc, "id")
		if err != nil {
			return err
		}
		if !alive {
			return fmt.Errorf("%s is not alive again", svc)
		}
		return nil
	})
}

// waitLeaderNot waits until client sees a leader other than svc, and returns it.
func waitLeaderNot(t *testing.T, svc string, client *api.Client) string {
	t.Helper()
	var leader string
	eventually(t, upgradeTimeout, func() (err error) {
		if leader, err = serviceOfLeader(client); err != nil {
			return err
		}
		if leader == svc {
			return fmt.Errorf("%s is still the leader", svc)
		}
		return nil
	})
	return leader
}

// -------------------------------------------------------------------------
// CHECKS
// -------------------------------------------------------------------------

// memberTag returns the tag of the server svc's serf member, as one live server
// sees it, and whether the member is alive.
func memberTag(client *api.Client, svc, tag string) (string, bool, error) {
	members, err := client.Agent().Members()
	if err != nil {
		return "", false, err
	}
	for _, m := range members.Members {
		if strings.HasPrefix(m.Name, svc+".") {
			return m.Tags[tag], m.Status == "alive", nil
		}
	}
	return "", false, fmt.Errorf("no serf member for %s", svc)
}

// appliedIndex returns the highest applied raft index among the given servers.
func appliedIndex(names ...string) (uint64, error) {
	var highest uint64
	for _, name := range names {
		self, err := servers[name].Agent().Self()
		if err != nil {
			return 0, err
		}
		var idx uint64
		if _, err := fmt.Sscan(self.Stats["raft"]["applied_index"], &idx); err != nil {
			return 0, fmt.Errorf("applied_index of %s: %w", name, err)
		}
		if idx > highest {
			highest = idx
		}
	}
	return highest, nil
}

// checkRaft waits until the servers in live have a leader, an autopilot that is
// healthy with failure tolerance 1, the voters recorded at the start, and an
// applied index not below the last one seen. It records the new index.
func (r *rolling) checkRaft(t *testing.T, live ...string) {
	t.Helper()
	_, client := via(t, exclude(live)...)
	eventually(t, upgradeTimeout, func() error {
		leader, err := client.Status().Leader()
		if err != nil {
			return err
		}
		if leader == "" {
			return fmt.Errorf("no leader")
		}
		health, _, err := client.Operator().AutopilotServerHealth(nil)
		if err != nil {
			return err
		}
		if !health.Healthy || (len(live) == 3 && health.FailureTolerance != 1) {
			return fmt.Errorf("autopilot healthy=%t failure tolerance=%d", health.Healthy, health.FailureTolerance)
		}
		for _, s := range health.Servers {
			if !s.Healthy {
				return fmt.Errorf("autopilot reports server %s unhealthy", s.Name)
			}
		}
		cfg, err := client.Operator().RaftGetConfiguration(nil)
		if err != nil {
			return err
		}
		voters := map[string]bool{}
		for _, s := range cfg.Servers {
			if s.Voter {
				voters[s.ID] = true
			}
		}
		if fmt.Sprint(sortedKeys(voters)) != fmt.Sprint(sortedKeys(r.peers)) {
			return fmt.Errorf("voters %v, want %v", sortedKeys(voters), sortedKeys(r.peers))
		}
		idx, err := appliedIndex(live...)
		if err != nil {
			return err
		}
		if idx < r.applied {
			return fmt.Errorf("applied index went back from %d to %d", r.applied, idx)
		}
		r.applied = idx
		return nil
	})
}

// exclude returns the servers not in live.
func exclude(live []string) []string {
	var out []string
	for _, name := range serverNames {
		found := false
		for _, l := range live {
			found = found || l == name
		}
		if !found {
			out = append(out, name)
		}
	}
	return out
}

// sortedKeys returns the keys of m in order.
func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// checkAllocs asserts every recorded job still has exactly the allocs it had
// before the first upgrade, each running on its node with its tasks never
// restarted. The state must hold on stablePolls consecutive polls, so a task
// restart that the client reports a moment after an upgrade fails the step that
// caused it rather than a later one.
func (r *rolling) checkAllocs(t *testing.T, client *api.Client) {
	t.Helper()
	stable := 0
	eventually(t, jobTimeout, func() error {
		if err := r.allocsUnchanged(client); err != nil {
			stable = 0
			return err
		}
		if stable++; stable < stablePolls {
			return fmt.Errorf("allocs unchanged on %d of %d consecutive polls", stable, stablePolls)
		}
		return nil
	})
}

// stablePolls is how many consecutive polls checkAllocs needs, one pollGap apart.
const stablePolls = 5

// allocsUnchanged reports the first difference from the recorded allocs.
func (r *rolling) allocsUnchanged(client *api.Client) error {
	for jobID, task := range r.jobs {
		list, _, err := client.Jobs().Allocations(jobID, true, nil)
		if err != nil {
			return err
		}
		found := 0
		for _, a := range list {
			node, ok := r.allocs[jobID][a.ID]
			if !ok && a.DesiredStatus != api.AllocDesiredStatusRun && a.ClientStatus == api.AllocClientStatusComplete {
				continue // stopped by an earlier drain, before the allocs were recorded
			}
			found++
			if !ok || a.NodeID != node {
				return fmt.Errorf("job %s has alloc %s on node %s that was not recorded", jobID, a.ID, a.NodeID)
			}
			if a.ClientStatus != api.AllocClientStatusRunning || a.DesiredStatus != api.AllocDesiredStatusRun {
				return fmt.Errorf("alloc %s of %s is %s, desired %s", a.ID, jobID, a.ClientStatus, a.DesiredStatus)
			}
			full, _, err := client.Allocations().Info(a.ID, nil)
			if err != nil {
				return err
			}
			state := full.TaskStates[task]
			if state == nil || state.State != "running" || state.Restarts != 0 {
				return fmt.Errorf("task %s of alloc %s is %+v, want running with no restarts", task, a.ID, state)
			}
		}
		if found != len(r.allocs[jobID]) {
			return fmt.Errorf("job %s has %d allocs, want %d", jobID, found, len(r.allocs[jobID]))
		}
	}
	return nil
}

// execTimeout bounds how long a job's allocs may take to start. An exec task
// builds its chroot by copying the node's system directories, and three clients
// doing that at once on one Docker host take longer than jobTimeout.
const execTimeout = 6 * time.Minute

// record notes the running allocs of a job, so later steps can check them.
func (r *rolling) record(t *testing.T, client *api.Client, jobID, task string, count int) {
	t.Helper()
	r.jobs[jobID] = task
	r.allocs[jobID] = map[string]string{}
	eventually(t, execTimeout, func() error {
		list, _, err := client.Jobs().Allocations(jobID, false, nil)
		if err != nil {
			return err
		}
		running := map[string]string{}
		for _, a := range list {
			if a.ClientStatus == api.AllocClientStatusRunning {
				running[a.ID] = a.NodeID
			}
		}
		if len(running) != count {
			return fmt.Errorf("%d of %d allocs of %s running, want %d", len(running), len(list), jobID, count)
		}
		r.allocs[jobID] = running
		return nil
	})
}

// volumeCount returns how many host volumes of any namespace the cluster
// holds, read through server via.
func volumeCount(client *api.Client) (int, error) {
	list, _, err := client.HostVolumes().List(&api.HostVolumeListRequest{}, &api.QueryOptions{Namespace: "*"})
	return len(list), err
}

// -------------------------------------------------------------------------
// TEST
// -------------------------------------------------------------------------

// TestUpgrade_Rolling upgrades a running 3-server, 3-client cluster from 0.1.1
// to the checkout one node at a time and proves the cluster stays whole, the
// jobs keep running, dynamic host volumes stay refused until every server is
// upgraded, and work once every node is.
func TestUpgrade_Rolling(t *testing.T) {
	r := &rolling{
		peers:  map[string]bool{},
		jobs:   map[string]string{},
		allocs: map[string]map[string]string{},
	}
	var leader0 string // the leader before any upgrade, upgraded last
	var order []string // servers in upgrade order

	step(t, "start_on_old_release", func(t *testing.T) {
		for _, name := range serverNames {
			// --- a server may not have the new token yet, so retry the read ---
			var v, tag string
			var alive bool
			eventually(t, formationTimeout, func() (err error) {
				if v, err = serverVersion(name); err != nil {
					return err
				}
				tag, alive, err = memberTag(servers[name], name, wanderVersionTag)
				return err
			})
			must.Eq(t, oldVersion, v, must.Sprintf("%s", name))
			must.True(t, alive)
			must.Eq(t, "", tag, must.Sprintf("%s gossips a %s tag before the upgrade", name, wanderVersionTag))
		}
		r.nodes = clientNodes(t)
		for _, n := range r.nodes {
			v, err := clientVersion(n.Service)
			must.NoError(t, err)
			must.Eq(t, oldVersion, v, must.Sprintf("%s", n.Service))
		}

		// --- ACLs were bootstrapped by TestMain: the token is required ---
		anon, err := newClient(serverAddrs[serverNames[0]], "")
		must.NoError(t, err)
		_, _, err = anon.Jobs().List(nil)
		must.Error(t, err)
		must.Eq(t, 403, httpStatus(err))

		cfg, err := servers[serverNames[0]].Operator().RaftGetConfiguration(nil)
		must.NoError(t, err)
		for _, s := range cfg.Servers {
			r.peers[s.ID] = true
		}
		must.MapLen(t, 3, r.peers)
		r.applied, err = appliedIndex(serverNames...)
		must.NoError(t, err)

		leader0, err = serviceOfLeader(servers[serverNames[0]])
		must.NoError(t, err)
	})

	// --- the jobs run in the test's own t, not a step's, so they are purged
	// when the whole test ends rather than when their step does ---
	r.record(t, admin(), runJob(t, admin(), "consul-service"), "sleep", 3)
	r.record(t, admin(), runJob(t, admin(), "upgrade-exec"), "sleep", 3)
	r.checkRaft(t, serverNames...)

	// --- followers first, the leader last ---
	for _, svc := range serverNames {
		if svc != leader0 {
			order = append(order, svc)
		}
	}
	for i, svc := range order {
		step(t, fmt.Sprintf("upgrade_follower_%d_%s", i+1, svc), func(t *testing.T) {
			r.upgradeServer(t, svc)
		})
	}

	// --- the gate: one server is still on 0.1.1 ---
	step(t, "host_volumes_refused_while_a_server_is_old", func(t *testing.T) {
		// A 0.1.1 server has no host volume RPC, so a request that reaches
		// one, or is forwarded to a 0.1.1 leader, fails with an unknown-RPC
		// error that only looks like a refusal. Stop the old server until the
		// leader is upgraded, then bring it back: the gate counts live and
		// failed servers alike, so the refusal is checked with it alive.
		t.Cleanup(func() { restoreAgent(t, leader0) })
		takeLeadershipFrom(t, leader0, servers[order[0]])
		r.checkRaft(t, serverNames...)
		l, err := serviceOfLeader(servers[order[0]])
		must.NoError(t, err)
		must.NotEq(t, leader0, l, must.Sprint("the old server leads, so a refusal would be an unknown RPC"))
		v, err := serverVersion(l)
		must.NoError(t, err)
		must.Eq(t, newVersion, v)

		// --- create and register both go through an upgraded server ---
		client := servers[order[0]]
		create := newVolume("default", "it-gate-create-"+unique(), "")
		create.PluginID = mkdirPlugin
		_, _, err = client.HostVolumes().Create(&api.HostVolumeCreateRequest{Volume: create},
			&api.WriteOptions{Namespace: "default"})
		must.Error(t, err)
		must.Eq(t, 503, httpStatus(err))
		must.StrContains(t, err.Error(), versionGateError)

		path := volumesRoot + "it-gate-" + unique()
		mustExec(t, r.nodes[0].Service, "mkdir", "-p", path)
		reg := newVolume("default", "it-gate-register-"+unique(), r.nodes[0].ID)
		reg.HostPath = path
		_, _, err = client.HostVolumes().Register(&api.HostVolumeRegisterRequest{Volume: reg},
			&api.WriteOptions{Namespace: "default"})
		must.Error(t, err)
		must.Eq(t, 503, httpStatus(err))
		must.StrContains(t, err.Error(), versionGateError)

		n, err := volumeCount(client)
		must.NoError(t, err)
		must.Eq(t, 0, n, must.Sprint("a refused create or register left a record"))

		// --- the old server is still up and still on 0.1.1 ---
		v, err = serverVersion(leader0)
		must.NoError(t, err)
		must.Eq(t, oldVersion, v)
		r.checkAllocs(t, client)
	})

	step(t, "upgrade_last_server_"+leader0, func(t *testing.T) {
		r.upgradeServer(t, leader0)
		for _, name := range serverNames {
			v, err := serverVersion(name)
			must.NoError(t, err)
			must.Eq(t, newVersion, v, must.Sprintf("%s", name))
		}
		_, _, err := admin().ACLTokens().Self(nil)
		must.NoError(t, err)
	})

	// --- servers on 0.1.2, clients on 0.1.1 ---
	// --- a new job is scheduled on the old clients by the new servers ---
	r.record(t, admin(), runJobAs(t, admin(), "consul-service", "it-upgrade-new", "", nil), "sleep", 3)

	step(t, "mixed_servers_new_clients_old", func(t *testing.T) {
		for _, n := range r.nodes {
			v, err := clientVersion(n.Service)
			must.NoError(t, err)
			must.Eq(t, oldVersion, v, must.Sprintf("%s", n.Service))
		}
		r.checkAllocs(t, admin())

		// --- no 0.1.1 client has a host volume plugin, so a create finds no
		// node: it is accepted, recorded as failed with no node and no client
		// call, whether or not the request names a node ---
		for nodeID, filtered := range map[string]int{"": 3, r.nodes[0].ID: 1} {
			name := "it-mixed-" + unique()
			vol := newVolume("default", name, nodeID)
			vol.PluginID = mkdirPlugin
			resp, _, err := admin().HostVolumes().Create(&api.HostVolumeCreateRequest{Volume: vol},
				&api.WriteOptions{Namespace: "default"})
			must.NoError(t, err)
			must.Eq(t, api.HostVolumeStateFailed, resp.Volume.State)
			must.Eq(t, "", resp.Volume.NodeID)
			must.Eq(t, fmt.Sprintf("%s%d", noPluginDiagnostic, filtered), resp.Volume.StatusDescription)
			for _, n := range r.nodes {
				info, err := advertised(n.ID, name)
				must.NoError(t, err)
				must.Nil(t, info, must.Sprintf("%s advertises %s", n.Service, name))
			}

			_, err = admin().HostVolumes().Delete(resp.Volume.ID, false, &api.WriteOptions{Namespace: "default"})
			must.NoError(t, err)
			eventually(t, volumeTimeout, func() error { return volumeGone("default", resp.Volume.ID) })
		}
		n, err := volumeCount(admin())
		must.NoError(t, err)
		must.Eq(t, 0, n)
	})

	// --- clients one at a time, keeping node IDs ---
	for i, node := range r.nodes {
		step(t, fmt.Sprintf("upgrade_client_%d_%s", i+1, node.Service), func(t *testing.T) {
			mustExec(t, node.Service, "cp", hostVolumesConfig, hostVolumesConfigDst)
			upgradeNode(t, node.Service)
			waitAgentUp(t, node.Service)

			eventually(t, upgradeTimeout, func() error {
				n, _, err := admin().Nodes().Info(node.ID, nil)
				if err != nil {
					return err
				}
				if n.Status != api.NodeStatusReady || n.SchedulingEligibility != api.NodeSchedulingEligible {
					return fmt.Errorf("node %s is %s, %s", node.Service, n.Status, n.SchedulingEligibility)
				}
				if n.Attributes[mkdirAttribute] == "" {
					return fmt.Errorf("node %s does not fingerprint %s", node.Service, mkdirAttribute)
				}
				v, err := clientVersion(node.Service)
				if err != nil {
					return err
				}
				if v != newVersion {
					return fmt.Errorf("client %s reports %s", node.Service, v)
				}
				return nil
			})
			must.Eq(t, len(r.nodes), len(clientNodes(t)))

			// --- the tasks outlive the agent and are reattached: the same
			// allocs run on every node with no task restarted, for raw_exec
			// and exec alike, across the change of binary ---
			r.checkAllocs(t, admin())
			r.checkRaft(t, serverNames...)
		})
	}

	// --- everything on 0.1.2 ---
	step(t, "host_volume_after_upgrade", func(t *testing.T) {
		_, _, err := admin().ACLTokens().Self(nil)
		must.NoError(t, err)

		name := "it-upgraded-" + unique()
		marker := "marker-" + unique()
		vol := createVolume(t, admin(), "default", name, "")
		writer := volumeJob(t, "it-up-writer-"+unique(), name,
			fmt.Sprintf("echo %s > /data/marker; exec sleep 1000000", marker), nil)
		runningAllocs(t, admin(), writer, 1)
		node := serviceOfNode(t, vol.NodeID)
		must.Eq(t, marker, mustExec(t, node, "cat", vol.HostPath+"/marker"))

		_, _, err = admin().Jobs().Deregister(writer, false, nil)
		must.NoError(t, err)
		waitAllocsStopped(t, "default", writer)

		reader := volumeJob(t, "it-up-reader-"+unique(), name,
			"cp /data/marker /local/seen; exec sleep 1000000",
			map[string]string{"read_only": "true", "access_mode": "single-node-reader-only"})
		allocs := runningAllocs(t, admin(), reader, 1)
		eventually(t, volumeTimeout, func() error {
			got, err := allocFile(admin(), allocs[0].ID, "run/local/seen")
			if err != nil {
				return err
			}
			if strings.TrimSpace(got) != marker {
				return fmt.Errorf("read %q, want %q", got, marker)
			}
			return nil
		})

		r.checkAllocs(t, admin())
		r.checkRaft(t, serverNames...)
	})
}
