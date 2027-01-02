// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobconv

import (
	"encoding/json"
	"testing"

	api "github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// roundTrip sends a server job out as the HTTP API encodes it, decodes it as
// an api.Job the way a controller would, and converts it back. This is the
// path a mutating admission controller puts a job through, minus the patch.
func roundTrip(t *testing.T, job *structs.Job) *structs.Job {
	t.Helper()

	encoded, err := json.Marshal(job)
	must.NoError(t, err)

	var decoded api.Job
	must.NoError(t, json.Unmarshal(encoded, &decoded))

	converted, err := ApiJobToStructJobStrict(&decoded)
	must.NoError(t, err)
	return converted
}

// TestRoundTrip_SpecChanged is the guarantee a mutating controller rests on: a
// job that goes out and comes back unchanged must not look like a new version,
// or every register of an unchanged job would write one.
//
// The job is sent through the conversion once first, because a job submitted
// over HTTP has already been through api.Job's Canonicalize, which fills
// service defaults that the server's own Canonicalize does not. What is
// checked here is that the conversion is idempotent from that point, which is
// the state every submitted job is in.
func TestRoundTrip_SpecChanged(t *testing.T) {
	ci.Parallel(t)

	cases := map[string]func() *structs.Job{
		"service job":       mock.Job,
		"batch job":         mock.BatchJob,
		"system job":        mock.SystemJob,
		"periodic job":      mock.PeriodicJob,
		"connect job":       mock.ConnectJob,
		"job with volumes":  jobWithVolumes,
		"job with a vault":  jobWithVault,
		"job with services": mock.Job,
	}

	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			ci.Parallel(t)

			job := build()
			job.Canonicalize()
			job = roundTrip(t, job)
			job.Canonicalize()

			converted := roundTrip(t, job)
			converted.Canonicalize()

			must.False(t, job.SpecChanged(converted),
				must.Sprintf("the job changed across a round trip; %s", specDiff(t, job, converted)))
		})
	}
}

// TestRoundTrip_TaskConfigNumbers covers the trap in the round trip: a number
// in Task.Config is an int in the server's job and a float64 after JSON
// decoding, which would make every job with one look changed.
func TestRoundTrip_TaskConfigNumbers(t *testing.T) {
	ci.Parallel(t)

	job := mock.Job()
	job.TaskGroups[0].Tasks[0].Config = map[string]any{
		"command":      "/bin/sleep",
		"args":         []string{"1000"},
		"port_map":     []map[string]int{{"http": 8080}},
		"cpu_hard_cap": true,
		"pids_limit":   2048,
		"memory_mb":    256,
	}
	job.Canonicalize()
	job = roundTrip(t, job)
	job.Canonicalize()

	converted := roundTrip(t, job)
	converted.Canonicalize()

	must.False(t, job.SpecChanged(converted),
		must.Sprintf("numbers in Task.Config changed across a round trip:\nbefore %#v\nafter  %#v",
			job.TaskGroups[0].Tasks[0].Config, converted.TaskGroups[0].Tasks[0].Config))
}

// TestRoundTrip_DropsFieldsTheConversionDoesNotCarry records what a caller has
// to copy back itself. The conversion was written for fresh submissions, so a
// stored job's server-maintained fields do not survive it. A caller that
// round-trips a job must restore them from the job it started with.
func TestRoundTrip_DropsFieldsTheConversionDoesNotCarry(t *testing.T) {
	ci.Parallel(t)

	job := mock.Job()
	job.Version = 7
	job.Stable = true
	job.Status = structs.JobStatusRunning
	job.StatusDescription = "running"
	job.CreateIndex = 11
	job.ModifyIndex = 12
	job.JobModifyIndex = 13
	job.SubmitTime = 1700000000
	job.ParentID = "parent"
	job.Dispatched = true
	job.DispatchIdempotencyToken = "token"
	job.NomadTokenID = "accessor"
	job.Canonicalize()

	converted := roundTrip(t, job)

	must.Eq(t, uint64(0), converted.Version)
	must.False(t, converted.Stable)
	must.Eq(t, "", converted.Status)
	must.Eq(t, "", converted.StatusDescription)
	must.Eq(t, uint64(0), converted.CreateIndex)
	must.Eq(t, uint64(0), converted.ModifyIndex)
	must.Eq(t, uint64(0), converted.JobModifyIndex)
	must.Eq(t, int64(0), converted.SubmitTime)
	must.Eq(t, "", converted.ParentID)
	must.False(t, converted.Dispatched)
	must.Eq(t, "", converted.DispatchIdempotencyToken)
	must.Eq(t, "", converted.NomadTokenID)
}

func jobWithVolumes() *structs.Job {
	job := mock.Job()
	job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{
		"data": {
			Name:     "data",
			Type:     structs.VolumeTypeHost,
			Source:   "data",
			ReadOnly: true,
		},
		"csi": {
			Name:           "csi",
			Type:           structs.VolumeTypeCSI,
			Source:         "csi-volume",
			AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
			AccessMode:     structs.CSIVolumeAccessModeSingleNodeWriter,
			MountOptions: &structs.CSIMountOptions{
				FSType:     "ext4",
				MountFlags: []string{"noatime"},
			},
		},
	}
	job.TaskGroups[0].Tasks[0].VolumeMounts = []*structs.VolumeMount{
		{Volume: "data", Destination: "/srv/data", ReadOnly: true},
	}
	return job
}

func jobWithVault() *structs.Job {
	job := mock.Job()
	job.TaskGroups[0].Tasks[0].Vault = &structs.Vault{
		Cluster:              structs.VaultDefaultCluster,
		Policies:             []string{"read"},
		ChangeMode:           structs.VaultChangeModeRestart,
		Env:                  true,
		DisableFile:          false,
		AllowTokenExpiration: false,
	}
	return job
}

// specDiff names the first block of a job that differs after a round trip, so
// a failure points at the field rather than printing two whole jobs.
func specDiff(t *testing.T, before, after *structs.Job) string {
	t.Helper()
	diff, err := before.Diff(after, true)
	if err != nil {
		return "the diff itself failed: " + err.Error()
	}
	out, err := json.MarshalIndent(diff, "", "  ")
	if err != nil {
		return "the diff could not be encoded: " + err.Error()
	}
	return string(out)
}

// TestRoundTrip_AppliesApiDefaults records the one change a round trip makes
// to a job that never went through the HTTP API: it gains the defaults
// api.Job's Canonicalize fills and the server's does not. Every job submitted
// over HTTP already carries them, so a mutating controller does not introduce
// them in practice — but a caller that round-trips a job the server built
// itself would, which is why an empty patch must skip the round trip
// altogether.
func TestRoundTrip_AppliesApiDefaults(t *testing.T) {
	ci.Parallel(t)

	job := mock.Job()
	job.Canonicalize()
	service := job.TaskGroups[0].Tasks[0].Services[0]
	must.Eq(t, "", service.AddressMode)
	must.Eq(t, "", service.OnUpdate)

	converted := roundTrip(t, job)
	convertedService := converted.TaskGroups[0].Tasks[0].Services[0]
	must.Eq(t, "auto", convertedService.AddressMode)
	must.Eq(t, "require_healthy", convertedService.OnUpdate)
	must.True(t, job.SpecChanged(converted))
}
