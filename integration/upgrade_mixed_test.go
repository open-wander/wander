// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Mixed Version Upgrade Test
//
// Project: Wander
//
// Upgrades a cluster from the latest release and changes its state while the
// servers are on different versions: a node drain, a garbage collection and a
// variable write, once with the release leading and once with the checkout
// leading. Every server must hold the same state after each, because a Raft
// entry that two versions apply differently leaves the cluster diverged with
// nothing in the logs. Every name is synthetic.
// -------------------------------------------------------------------------------

//go:build integration && upgrade

package integration

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

const (
	// maxStop bounds how long a server of the checkout may take to stop.
	maxStop = 10 * time.Second

	// newFieldGateError is the refusal of a job that uses a field the release
	// does not know, while a server still runs the release.
	newFieldGateError = "max_run_duration refused"
)

// serverState describes the jobs, nodes, allocs and variables in the named
// server's own copy of the state.
func serverState(name string) (string, error) {
	client, q := servers[name], &api.QueryOptions{AllowStale: true, Namespace: "*"}
	var lines []string

	jobs, _, err := client.Jobs().List(q)
	if err != nil {
		return "", err
	}
	for _, j := range jobs {
		lines = append(lines, fmt.Sprintf("job %s %s %d", j.ID, j.Status, j.ModifyIndex))
	}
	nodes, _, err := client.Nodes().List(q)
	if err != nil {
		return "", err
	}
	for _, n := range nodes {
		drain := "never"
		if n.LastDrain != nil {
			drain = fmt.Sprintf("%s by %s at %s", n.LastDrain.Status, n.LastDrain.AccessorID, n.LastDrain.UpdatedAt.UTC())
		}
		lines = append(lines, fmt.Sprintf("node %s %s %s %d, drained: %s", n.ID, n.Status, n.SchedulingEligibility, n.ModifyIndex, drain))
	}
	allocs, _, err := client.Allocations().List(q)
	if err != nil {
		return "", err
	}
	for _, a := range allocs {
		lines = append(lines, fmt.Sprintf("alloc %s %s %s %d", a.ID, a.DesiredStatus, a.ClientStatus, a.ModifyIndex))
	}
	vars, _, err := client.Variables().List(q)
	if err != nil {
		return "", err
	}
	for _, v := range vars {
		lines = append(lines, fmt.Sprintf("variable %s %d", v.Path, v.ModifyIndex))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n"), nil
}

// checkSameState waits until every server holds the same state.
func checkSameState(t *testing.T) {
	t.Helper()
	eventually(t, replicationTimeout, func() error {
		first, err := serverState(serverNames[0])
		if err != nil {
			return err
		}
		for _, name := range serverNames[1:] {
			other, err := serverState(name)
			if err != nil {
				return err
			}
			if other != first {
				return fmt.Errorf("%s and %s differ:\n%s\n--- and ---\n%s", serverNames[0], name, first, other)
			}
		}
		return nil
	})
}

// changeState writes a variable, drains node, makes it eligible again and
// collects garbage through client, and checks every server after it.
func (r *rolling) changeState(t *testing.T, client *api.Client, node clientNode) {
	t.Helper()

	path := "integration/upgrade-" + unique()
	_, _, err := client.Variables().Create(&api.Variable{Path: path, Items: api.VariableItems{"marker": path}}, nil)
	must.NoError(t, err)
	for _, name := range serverNames {
		eventually(t, replicationTimeout, func() error {
			v, _, err := servers[name].Variables().Read(path, &api.QueryOptions{AllowStale: true})
			if err != nil {
				return err
			}
			if v.Items["marker"] != path {
				return fmt.Errorf("%s reads marker %q, want %q", name, v.Items["marker"], path)
			}
			return nil
		})
	}

	token, _, err := client.ACLTokens().Self(nil)
	must.NoError(t, err)
	started := time.Now()
	_, err = client.Nodes().UpdateDrainOpts(node.ID, &api.DrainOptions{
		DrainSpec: &api.DrainSpec{Deadline: time.Minute},
	}, nil)
	must.NoError(t, err)
	eventually(t, jobTimeout, func() error {
		n, _, err := client.Nodes().Info(node.ID, nil)
		if err != nil {
			return err
		}
		if n.DrainStrategy != nil || n.LastDrain == nil || n.LastDrain.Status != api.DrainStatusComplete {
			return fmt.Errorf("%s is still draining: %+v", node.Service, n.LastDrain)
		}
		// The nodes and this host have the same clock.
		if n.LastDrain.UpdatedAt.Before(started.Add(-time.Second)) {
			return fmt.Errorf("%s records an earlier drain: %+v", node.Service, n.LastDrain)
		}
		if n.LastDrain.AccessorID != token.AccessorID {
			return fmt.Errorf("%s was drained by %q, want %q", node.Service, n.LastDrain.AccessorID, token.AccessorID)
		}
		return nil
	})
	_, err = client.Nodes().ToggleEligibility(node.ID, true, nil)
	must.NoError(t, err)

	// --- the drain moved the node's allocs, so the new ones are the baseline ---
	for jobID, task := range r.jobs {
		r.record(t, client, jobID, task, len(r.nodes))
	}
	must.NoError(t, client.System().GarbageCollect())
	r.checkAllocs(t, client)
	r.checkRaft(t, serverNames...)
	checkSameState(t)
}

// stopTimed stops the server in svc and checks how long it took.
func stopTimed(t *testing.T, svc string) {
	t.Helper()
	start := time.Now()
	agentctl(t, svc, "stop")
	took := time.Since(start)
	t.Logf("%s stopped in %s", svc, took)
	must.Less(t, maxStop, took, must.Sprintf("%s", svc))
}

// jobWithNewField returns a copy of the registered job from, under id, that
// uses a field the release does not know.
func jobWithNewField(t *testing.T, client *api.Client, from, id string) *api.Job {
	t.Helper()
	job, _, err := client.Jobs().Info(from, nil)
	must.NoError(t, err)
	count, limit := 1, time.Hour
	jobType := api.JobTypeBatch
	job.ID, job.Name, job.Type = &id, &id, &jobType
	group := job.TaskGroups[0]
	group.Count, group.MaxRunDuration = &count, &limit
	group.Update, group.Migrate, group.ReschedulePolicy = nil, nil, nil
	job.Update = nil
	return job
}

// TestUpgrade_MixedVersions upgrades a running cluster from the latest release
// one node at a time, and changes the cluster's state at each mix of versions.
func TestUpgrade_MixedVersions(t *testing.T) {
	must.NotEq(t, firstRelease, oldVersion, must.Sprint("set UPGRADE_FROM to a release this test covers"))

	r := &rolling{
		peers:  map[string]bool{},
		jobs:   map[string]string{},
		allocs: map[string]map[string]string{},
	}
	var leader0 string
	var followers []string

	step(t, "start_on_old_release", func(t *testing.T) {
		for _, name := range serverNames {
			eventually(t, formationTimeout, func() error {
				v, err := serverVersion(name)
				if err != nil {
					return err
				}
				if v != oldVersion {
					return fmt.Errorf("%s reports %s, want %s", name, v, oldVersion)
				}
				return nil
			})
		}
		r.nodes = clientNodes(t)
		for _, n := range r.nodes {
			v, err := clientVersion(n.Service)
			must.NoError(t, err)
			must.Eq(t, oldVersion, v, must.Sprintf("%s", n.Service))
		}
		cfg, err := admin().Operator().RaftGetConfiguration(nil)
		must.NoError(t, err)
		for _, s := range cfg.Servers {
			r.peers[s.ID] = true
		}
		must.MapLen(t, 3, r.peers)
		leader0, err = serviceOfLeader(admin())
		must.NoError(t, err)
		for _, name := range serverNames {
			if name != leader0 {
				followers = append(followers, name)
			}
		}
	})

	service := runJob(t, admin(), "consul-service")
	exec := runJob(t, admin(), "upgrade-exec")
	r.record(t, admin(), service, "sleep", len(r.nodes))
	r.record(t, admin(), exec, "sleep", len(r.nodes))
	r.checkRaft(t, serverNames...)

	step(t, "old_leader_new_follower", func(t *testing.T) {
		r.upgradeServer(t, followers[0])
		leader, err := serviceOfLeader(servers[followers[0]])
		must.NoError(t, err)
		must.Eq(t, leader0, leader)
		// --- through the new server, which forwards to the old leader ---
		r.changeState(t, servers[followers[0]], r.nodes[0])
	})

	limited := "it-upgrade-limited-" + unique()
	step(t, "new_leader_old_follower", func(t *testing.T) {
		r.upgradeServer(t, followers[1])
		t.Cleanup(func() { restoreAgent(t, leader0) })
		client := servers[followers[0]]
		takeLeadershipFrom(t, leader0, client)
		r.checkRaft(t, serverNames...)
		leader, err := serviceOfLeader(client)
		must.NoError(t, err)
		must.SliceContains(t, followers, leader)

		// --- the old server would drop the field from its copy of the job ---
		_, _, err = client.Jobs().Register(jobWithNewField(t, client, exec, limited), nil)
		must.Error(t, err)
		must.Eq(t, 503, httpStatus(err))
		must.StrContains(t, err.Error(), newFieldGateError)

		// --- through the old server, which forwards to the new leader ---
		r.changeState(t, servers[leader0], r.nodes[1])
	})

	step(t, "all_servers_new_clients_old", func(t *testing.T) {
		r.upgradeServer(t, leader0)
		_, _, err := admin().Jobs().Register(jobWithNewField(t, admin(), exec, limited), nil)
		must.NoError(t, err)
		t.Cleanup(func() {
			_, _, err := admin().Jobs().Deregister(limited, true, nil)
			must.NoError(t, err)
		})
		for _, name := range serverNames {
			eventually(t, replicationTimeout, func() error {
				job, _, err := servers[name].Jobs().Info(limited, &api.QueryOptions{AllowStale: true})
				if err != nil {
					return err
				}
				if got := job.TaskGroups[0].MaxRunDuration; got == nil || *got != time.Hour {
					return fmt.Errorf("%s holds max_run_duration %v, want 1h", name, got)
				}
				return nil
			})
		}
		r.changeState(t, admin(), r.nodes[2])
	})

	for i, node := range r.nodes {
		step(t, fmt.Sprintf("upgrade_client_%d_%s", i+1, node.Service), func(t *testing.T) {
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
				v, err := clientVersion(node.Service)
				if err != nil {
					return err
				}
				if v != newVersion {
					return fmt.Errorf("client %s reports %s", node.Service, v)
				}
				return nil
			})
			r.checkAllocs(t, admin())
		})
	}

	step(t, "all_new", func(t *testing.T) {
		r.changeState(t, admin(), r.nodes[0])

		// --- a leader that was suspended until another took over keeps running
		// and steps down, which is when a server once failed to stop ---
		former, err := serviceOfLeader(admin())
		must.NoError(t, err)
		t.Cleanup(func() { restoreAgent(t, former) })
		_, other := via(t, former)
		mustExec(t, former, "sh", "-c", "kill -STOP $(cat /run/agent.pid)")
		t.Cleanup(func() {
			_, _, _ = execIn(former, "sh", "-c", "kill -CONT $(cat /run/agent.pid)")
		})
		leader := waitLeaderNot(t, former, other)
		mustExec(t, former, "sh", "-c", "kill -CONT $(cat /run/agent.pid)")
		waitAgentUp(t, former)
		r.checkRaft(t, serverNames...)
		stopTimed(t, former)
		agentctl(t, former, "start")
		waitAgentUp(t, former)
		r.checkRaft(t, serverNames...)

		// --- and one that is leading ---
		t.Cleanup(func() { restoreAgent(t, leader) })
		stopTimed(t, leader)
		agentctl(t, leader, "start")
		waitAgentUp(t, leader)
		r.checkRaft(t, serverNames...)
		r.checkAllocs(t, admin())
		checkSameState(t)
	})
}
