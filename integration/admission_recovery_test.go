// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Recovery Rehearsal
//
// Project: Wander
//
// Runs the recovery runbook of docs/operations/admission-controllers.md on the
// integration cluster. A controller that refuses every job is configured on all
// three servers, a job write is refused whichever server it reaches, the
// namespace is taken out of the controller's way with a reload, the write
// succeeds, and the controller is then restored and removed. Every key the
// runbook tells an operator to change is read out of the document, so what is
// rehearsed is what the document says. The controller is the example in
// admission/example/controller, cross-compiled for the node image and copied in
// with its checksum, so the binary the servers run is the one that was hashed.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	// admissionRunbookPath is the document this rehearsal runs.
	admissionRunbookPath = "../docs/operations/admission-controllers.md"

	// admissionPluginDir is the directory the servers load the controller
	// from. The runbook's own example uses it.
	admissionPluginDir = "/opt/wander/admission"

	// admissionConfigPath is where the rehearsal writes the admission block.
	// The agent is started with -config=/etc/wander, a directory, so a file
	// added there is read on the next reload.
	admissionConfigPath = "/etc/wander/admission.hcl"

	// admissionControllerName is the controller's configured name, which is
	// what errors, logs, metrics and the record call it.
	admissionControllerName = "rehearsal"

	// admissionViolationCode is what the controller refuses jobs with.
	admissionViolationCode = "rehearsal.refused"

	// admissionUser is the unprivileged user the controller runs as. The agent
	// in a node container runs as root, and a controller never does, so the
	// configuration has to name one, as the runbook's own example does.
	admissionUser = "wander-admission"

	// admissionTimeout bounds waiting for three servers to pick up a reload.
	admissionTimeout = 90 * time.Second
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// admissionRunbook returns the recovery runbook, failing the test when it has
// moved, so a renamed document is a failure rather than a skipped rehearsal.
func admissionRunbook(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(admissionRunbookPath)
	must.NoError(t, err, must.Sprintf("the rehearsal needs %s", admissionRunbookPath))
	return string(content)
}

// mustSay fails unless the runbook tells an operator to do what the rehearsal
// is about to do.
func mustSay(t *testing.T, runbook string, instructions ...string) {
	t.Helper()
	for _, instruction := range instructions {
		must.StrContains(t, runbook, instruction,
			must.Sprintf("%s does not mention %q", admissionRunbookPath, instruction))
	}
}

// buildExampleController cross-compiles the example controller for the node
// image and returns its bytes and their checksum.
func buildExampleController(t *testing.T) ([]byte, string) {
	t.Helper()

	out := filepath.Join(t.TempDir(), "controller")
	cmd := exec.Command("go", "build", "-o", out, "./example/controller")
	cmd.Dir = "../admission"
	cmd.Env = append(os.Environ(),
		"GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	built, err := cmd.CombinedOutput()
	must.NoError(t, err, must.Sprintf("build the example controller: %s", built))

	binary, err := os.ReadFile(out)
	must.NoError(t, err)
	sum := sha256.Sum256(binary)
	return binary, hex.EncodeToString(sum[:])
}

// installExampleController puts the controller in every server, with the
// ownership and mode the runbook's install commands set. The directory is
// prepared with install(1) so the strict-mode walk over plugin_dir and its
// parents passes for the reason the document gives.
func installExampleController(t *testing.T, binary []byte) {
	t.Helper()

	for _, svc := range serverNames {
		// The controller's user. useradd fails if it is already there, which
		// it is on a second run against the same stack.
		if out, code, err := execIn(svc, "useradd", "--system",
			"--no-create-home", "--shell", "/usr/sbin/nologin", admissionUser); err != nil {
			t.Fatalf("adding %s in %s: %v %s", admissionUser, svc, err, out)
		} else if code != 0 {
			mustExec(t, svc, "id", admissionUser)
		}

		mustExec(t, svc, "install", "-d", "-o", "root", "-g", "root", "-m", "0755",
			admissionPluginDir)

		ctr, err := cluster.ServiceContainer(context.Background(), svc)
		must.NoError(t, err)
		must.NoError(t, ctr.CopyToContainer(context.Background(), binary,
			admissionPluginDir+"/controller", 0o555))

		// CopyToContainer does not set the owner, so the mode and owner the
		// checks want are set afterwards.
		mustExec(t, svc, "chown", "root:root", admissionPluginDir+"/controller")
		mustExec(t, svc, "chmod", "0555", admissionPluginDir+"/controller")
	}
}

// admissionBlock is the server configuration the rehearsal writes. skip is the
// namespaces the controller is not called for.
func admissionBlock(sum string, skip []string) string {
	quoted := make([]string, 0, len(skip))
	for _, ns := range skip {
		quoted = append(quoted, fmt.Sprintf("%q", ns))
	}
	return fmt.Sprintf(`server {
  admission {
    plugin_dir = %q

    controller %q {
      plugin          = "controller"
      sha256          = %q
      timeout         = "5s"
      failure_policy  = "fail"
      skip_namespaces = [%s]
      user            = %q
      env = {
        WANDER_EXAMPLE_NAME              = %q
        WANDER_EXAMPLE_VIOLATION_CODE    = %q
        WANDER_EXAMPLE_VIOLATION_MESSAGE = "the rehearsal controller refuses every job"
      }
    }
  }
}
`, admissionPluginDir, admissionControllerName, sum, strings.Join(quoted, ", "),
		admissionUser, admissionControllerName, admissionViolationCode)
}

// configureAdmission writes the admission block to every server and reloads
// them, then waits until every server advertises a fingerprint it was not
// advertising before, which is how an operator sees that a reload landed
// everywhere. Waiting for the tag to merely be present would return at once
// when the change is from one configuration to another.
func configureAdmission(t *testing.T, block string) {
	t.Helper()

	before := admissionFingerprints(t)
	for _, svc := range serverNames {
		ctr, err := cluster.ServiceContainer(context.Background(), svc)
		must.NoError(t, err)
		must.NoError(t, ctr.CopyToContainer(context.Background(), []byte(block),
			admissionConfigPath, 0o644))
	}
	reloadServers(t)

	eventually(t, admissionTimeout, func() error {
		members, err := admin().Agent().Members()
		if err != nil {
			return err
		}
		seen := 0
		for _, member := range members.Members {
			if member.Status != "alive" {
				continue
			}
			seen++
			tag := member.Tags["wander_admission"]
			if tag == "" {
				return fmt.Errorf("server %s advertises no admission fingerprint", member.Name)
			}
			if tag == before[member.Name] {
				return fmt.Errorf("server %s still advertises %s", member.Name, tag)
			}
		}
		if seen != len(serverNames) {
			return fmt.Errorf("saw %d servers, want %d", seen, len(serverNames))
		}
		return nil
	})
}

// removeAdmission takes the block away again and reloads, leaving the cluster
// as the rest of the suite expects it.
func removeAdmission(t *testing.T) {
	t.Helper()

	for _, svc := range serverNames {
		if out, code, err := execIn(svc, "rm", "-f", admissionConfigPath); err != nil || code != 0 {
			t.Logf("removing %s in %s: %v %d %s", admissionConfigPath, svc, err, code, out)
		}
	}
	reloadServers(t)
	if err := settle(admissionTimeout, func() error { return admissionTagged(false) }); err != nil {
		t.Errorf("the admission configuration was not removed: %v", err)
	}
}

// reloadServers sends SIGHUP to every server's agent, which is what
// `systemctl reload wander` does on a real host.
func reloadServers(t *testing.T) {
	t.Helper()
	for _, svc := range serverNames {
		agentctl(t, svc, "reload")
	}
}

// admissionTagged reports whether every server advertises an admission
// fingerprint, or none does.
func admissionTagged(want bool) error {
	members, err := admin().Agent().Members()
	if err != nil {
		return err
	}
	seen := 0
	for _, member := range members.Members {
		if member.Status != "alive" {
			continue
		}
		seen++
		if _, ok := member.Tags["wander_admission"]; ok != want {
			return fmt.Errorf("server %s: admission tag present=%t, want %t",
				member.Name, ok, want)
		}
	}
	if seen != len(serverNames) {
		return fmt.Errorf("saw %d servers, want %d", seen, len(serverNames))
	}
	return nil
}

// waitForAdmissionTag waits until every server agrees about the admission
// configuration.
func waitForAdmissionTag(t *testing.T, want bool) {
	t.Helper()
	eventually(t, admissionTimeout, func() error { return admissionTagged(want) })
}

// admissionFingerprints are the fingerprints the servers advertise, which must
// be the same on all of them for them to admit jobs the same way.
func admissionFingerprints(t *testing.T) map[string]string {
	t.Helper()
	members, err := admin().Agent().Members()
	must.NoError(t, err)

	tags := map[string]string{}
	for _, member := range members.Members {
		if member.Status == "alive" {
			tags[member.Name] = member.Tags["wander_admission"]
		}
	}
	return tags
}

// rehearsalJob is a job the controller is asked about. It is never meant to
// run, so it asks for nothing a client has to provide.
func rehearsalJob(id string) *api.Job {
	job := api.NewServiceJob(id, id, "global", 50)
	job.Datacenters = []string{"dc1"}
	group := api.NewTaskGroup("web", 1)
	task := api.NewTask("app", "raw_exec")
	task.Config = map[string]any{"command": "/bin/true"}
	group.AddTask(task)
	job.AddTaskGroup(group)
	return job
}

// registerOn registers the job through one server and returns the error.
func registerOn(svc, id string) error {
	_, _, err := servers[svc].Jobs().Register(rehearsalJob(id), nil)
	return err
}

// -------------------------------------------------------------------------
// TESTS
// -------------------------------------------------------------------------

// TestAdmission_RecoveryRunbook rehearses the recovery runbook: a controller
// that refuses every job is configured, a write is refused whichever server it
// reaches, the namespace is taken out of the controller's way with a reload,
// the write succeeds, and the controller is restored and then removed.
//
// The cluster runs a development build, which does not meet the record's
// version gate, so no admission record is written here. The runbook says so and
// the rehearsal does not look for one.
func TestAdmission_RecoveryRunbook(t *testing.T) {
	runbook := admissionRunbook(t)
	mustSay(t, runbook,
		"install -d -o root -g root -m 0755 /opt/wander/admission",
		"plugin_dir    = \"/opt/wander/admission\"",
		"`skip_namespaces`",
		"systemctl reload wander",
		`user            = "wander-admission"`,
		"wander_admission",
		"server members -verbose",
	)

	binary, sum := buildExampleController(t)
	installExampleController(t, binary)
	t.Cleanup(func() { removeAdmission(t) })

	// --- The controller refuses every job in every namespace ---
	configureAdmission(t, admissionBlock(sum, nil))

	// Every server has the same configuration, so a job is admitted the same
	// way whichever one it reaches. That is what the tag is for.
	fingerprints := admissionFingerprints(t)
	must.MapLen(t, len(serverNames), fingerprints)
	var first string
	for name, tag := range fingerprints {
		must.StrNotEqFold(t, "", tag, must.Sprintf("server %s advertises no fingerprint", name))
		if first == "" {
			first = tag
			continue
		}
		must.Eq(t, first, tag, must.Sprintf("server %s advertises a different fingerprint", name))
	}

	// A write is refused by every server, with the controller's own code. The
	// job is never written, so there is nothing to clean up.
	for _, svc := range serverNames {
		err := registerOn(svc, "rehearsal-refused-"+unique())
		must.Error(t, err, must.Sprintf("%s admitted a job the controller refuses", svc))
		must.Eq(t, 400, httpStatus(err), must.Sprintf("%s: %v", svc, err))
		must.StrContains(t, err.Error(), admissionViolationCode)
		must.StrContains(t, err.Error(), admissionControllerName)
	}

	// --- Step 2 of the runbook: take the namespace out of its way ---
	configureAdmission(t, admissionBlock(sum, []string{api.DefaultNamespace}))

	jobID := "rehearsal-admitted-" + unique()
	t.Cleanup(func() {
		if _, _, err := admin().Jobs().Deregister(jobID, true, nil); err != nil {
			t.Logf("purging %s: %v", jobID, err)
		}
	})
	must.NoError(t, registerOn(serverNames[0], jobID))

	// The job is stored, so the skip let the write through rather than
	// swallowing it.
	eventually(t, admissionTimeout, func() error {
		job, _, err := admin().Jobs().Info(jobID, nil)
		if err != nil {
			return err
		}
		if job.ID == nil || *job.ID != jobID {
			return fmt.Errorf("the stored job is %v", job.ID)
		}
		return nil
	})

	// --- Step 4: the controller is restored by taking the entry away ---
	configureAdmission(t, admissionBlock(sum, nil))
	err := registerOn(serverNames[0], "rehearsal-refused-again-"+unique())
	must.Error(t, err, must.Sprint("the restored controller admitted a job"))
	must.Eq(t, 400, httpStatus(err))
}

// TestAdmission_NothingChangesWithoutAControllerConfigured checks the state the
// rest of the suite runs in: with no admission block, no server advertises a
// fingerprint and a job write goes through untouched. It runs after the
// rehearsal has put the cluster back, so it also checks that it did.
func TestAdmission_NothingChangesWithoutAControllerConfigured(t *testing.T) {
	waitForAdmissionTag(t, false)

	jobID := "admission-absent-" + unique()
	t.Cleanup(func() {
		if _, _, err := admin().Jobs().Deregister(jobID, true, nil); err != nil {
			t.Logf("purging %s: %v", jobID, err)
		}
	})
	must.NoError(t, registerOn(serverNames[0], jobID))

	// No record is stored for a job no controller was asked about, whatever
	// the version gate says.
	_, _, err := admin().Jobs().Admission(jobID, nil, nil)
	must.Error(t, err)
	must.Eq(t, 404, httpStatus(err), must.Sprintf("%v", err))
}
