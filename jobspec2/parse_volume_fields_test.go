// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"strings"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// Every volume field of a group and of a task volume_mount is read as written,
// and a field that is left out stays at its zero value: the parser supplies no
// type, source, access mode or attachment mode of its own.
func TestParse_VolumeFields(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  group "cache" {
    volume "full" {
      type            = "host"
      source          = "data-a"
      read_only       = true
      sticky          = true
      per_alloc       = false
      access_mode     = "single-node-reader-only"
      attachment_mode = "file-system"
    }
    volume "spread" {
      type      = "host"
      source    = "data-b"
      per_alloc = true
    }
    volume "bare" {
    }

    task "simple" {
      driver = "raw_exec"
      config {
        command = "/bin/true"
      }
      volume_mount {
        volume          = "full"
        destination     = "/data"
        read_only       = true
        propagation_mode = "host-to-task"
      }
      volume_mount {
        volume      = "spread"
        destination = "/spread"
      }
    }
  }
}
`
	job, err := ParseWithConfig(&ParseConfig{Path: "volumes.hcl", Body: []byte(hcl)})
	must.NoError(t, err)

	vols := job.TaskGroups[0].Volumes
	must.MapLen(t, 3, vols)

	full := vols["full"]
	must.Eq(t, "full", full.Name)
	must.Eq(t, "host", full.Type)
	must.Eq(t, "data-a", full.Source)
	must.True(t, full.ReadOnly)
	must.True(t, full.Sticky)
	must.False(t, full.PerAlloc)
	must.Eq(t, "single-node-reader-only", full.AccessMode)
	must.Eq(t, "file-system", full.AttachmentMode)

	spread := vols["spread"]
	must.True(t, spread.PerAlloc)
	must.False(t, spread.Sticky)
	must.False(t, spread.ReadOnly)
	must.Eq(t, "", spread.AccessMode)
	must.Eq(t, "", spread.AttachmentMode)

	bare := vols["bare"]
	must.Eq(t, "", bare.Type)
	must.Eq(t, "", bare.Source)

	mounts := job.TaskGroups[0].Tasks[0].VolumeMounts
	must.Len(t, 2, mounts)
	must.Eq(t, "full", *mounts[0].Volume)
	must.Eq(t, "/data", *mounts[0].Destination)
	must.True(t, *mounts[0].ReadOnly)
	must.Eq(t, "host-to-task", *mounts[0].PropagationMode)
	must.Nil(t, mounts[1].ReadOnly)
	must.Nil(t, mounts[1].PropagationMode)
}

// A volume key the parser does not know is an error, and a value is not
// checked against the allowed ones at parse time: that is left to job
// validation.
func TestParse_VolumeFields_UnknownKeyAndValues(t *testing.T) {
	ci.Parallel(t)

	const group = `
job "example" {
  group "cache" {
    volume "data" {
      type   = "host"
      source = "data-a"
      %s
    }
    task "simple" {
      driver = "raw_exec"
      config {
        command = "/bin/true"
      }
    }
  }
}
`
	build := func(extra string) []byte {
		return []byte(strings.Replace(group, "%s", extra, 1))
	}

	_, err := ParseWithConfig(&ParseConfig{Path: "k.hcl", Body: build(`nonsense = true`)})
	must.Error(t, err)

	job, err := ParseWithConfig(&ParseConfig{Path: "v.hcl", Body: build(`access_mode = "synthetic-mode"`)})
	must.NoError(t, err)
	must.Eq(t, "synthetic-mode", job.TaskGroups[0].Volumes["data"].AccessMode)
}
