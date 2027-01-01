// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// System Job Deployment Tests
//
// Project: Wander
//
// A system job rolls out through deployments when every server and client is
// recent enough to follow one, as all of this cluster's are.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

// deploymentTimeout bounds how long a system job's rollout across the three
// clients may take.
const deploymentTimeout = 3 * time.Minute

// TestSystemJob_Deployment proves a system job's first registration and its
// update each complete a deployment, and that every client runs the updated
// version, healthy, once the second one has.
func TestSystemJob_Deployment(t *testing.T) {
	client := servers["wander-server-1"]

	jobID := runJobAs(t, client, "system-deploy", "", "", map[string]string{"release": "1"})
	runningAllocs(t, client, jobID, 3)
	first := successfulDeployment(t, client, jobID, 0)
	must.Eq(t, 3, first.TaskGroups["app"].DesiredTotal)

	registerJob(t, client, "system-deploy", "", "", map[string]string{"release": "2"})
	second := successfulDeployment(t, client, jobID, 1)
	must.Eq(t, 3, second.TaskGroups["app"].DesiredTotal)
	must.Eq(t, 3, second.TaskGroups["app"].HealthyAllocs)

	for _, alloc := range runningAllocs(t, client, jobID, 3) {
		must.Eq(t, 1, alloc.JobVersion)
		must.NotNil(t, alloc.DeploymentStatus)
		must.NotNil(t, alloc.DeploymentStatus.Healthy)
		must.True(t, *alloc.DeploymentStatus.Healthy)
	}
}

// successfulDeployment waits until the job's latest deployment is for version
// and has succeeded, and returns it.
func successfulDeployment(t *testing.T, client *api.Client, jobID string, version uint64) *api.Deployment {
	t.Helper()
	var d *api.Deployment
	eventually(t, deploymentTimeout, func() error {
		latest, _, err := client.Jobs().LatestDeployment(jobID, nil)
		if err != nil {
			return err
		}
		if latest == nil || latest.JobVersion != version {
			return fmt.Errorf("no deployment of %s version %d yet", jobID, version)
		}
		if latest.Status != api.DeploymentStatusSuccessful {
			return fmt.Errorf("deployment %s is %s: %s", latest.ID, latest.Status, latest.StatusDescription)
		}
		d = latest
		return nil
	})
	return d
}
