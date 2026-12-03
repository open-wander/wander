// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Dynamic Host Volume Tests: Docker mount and snapshot restore
//
// Project: Wander
//
// A docker task writes through a dynamic host volume mount, and a server
// snapshot restore brings the volume records back as they were saved, leaving
// a volume created after the save as an orphan on its client. Every name and ID
// is synthetic.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

// shellImage is the tag of the image importShellImage builds on a client.
const shellImage = "wander-it/shell:1"

// importShellImage builds a small image on the client from the node's own
// /bin/sh, cat, sleep and their libraries, with docker import, so a docker
// task needs no registry. It is idempotent.
func importShellImage(t *testing.T, svc string) {
	t.Helper()
	script := `set -eu
if docker image inspect ` + shellImage + ` >/dev/null 2>&1; then exit 0; fi
root=$(mktemp -d)
for bin in /bin/sh /bin/cat /bin/sleep; do
  real=$(readlink -f "$bin")
  mkdir -p "$root$(dirname "$bin")" "$root$(dirname "$real")"
  cp "$real" "$root$real"
  [ "$real" = "$bin" ] || ln -sf "$real" "$root$bin"
  for lib in $(ldd "$real" | grep -o '/[^ ]*'); do
    mkdir -p "$root$(dirname "$lib")"
    cp -L "$lib" "$root$lib"
  done
done
mkdir -p "$root/data" "$root/tmp"
tar -C "$root" -c . | docker import - ` + shellImage + ` >/dev/null
rm -rf "$root"`
	mustExec(t, svc, "/bin/sh", "-c", script)
}

// TestHostVolumes_DockerTaskWrites mounts a dynamic volume into a docker task,
// which writes a marker that appears in the volume's directory on the client.
func TestHostVolumes_DockerTaskWrites(t *testing.T) {
	node := clientNodes(t)[0]
	importShellImage(t, node.Service)
	name := "it-docker-" + unique()
	marker := "marker-" + unique()
	vol := createVolume(t, admin(), "default", name, node.ID)

	job := runJobAs(t, admin(), "host-volume-docker", "it-docker-"+unique(), "", map[string]string{
		"image":  shellImage,
		"source": name,
		"script": fmt.Sprintf("echo %s > /data/marker; exec sleep 1000000", marker),
	})
	allocs := runningAllocs(t, admin(), job, 1)
	must.Eq(t, node.ID, allocs[0].NodeID)
	eventually(t, volumeTimeout, func() error {
		out, code, err := execIn(node.Service, "cat", vol.HostPath+"/marker")
		if err != nil {
			return err
		}
		if code != 0 || out != marker {
			return fmt.Errorf("marker is %q (exit %d), want %q", out, code, marker)
		}
		return nil
	})

	_, _, err := admin().Jobs().Deregister(job, false, nil)
	must.NoError(t, err)
	waitAllocsStopped(t, "default", job)
}

// TestHostVolumes_SnapshotRestore saves a server snapshot with a created and a
// registered volume, creates a third volume, and restores the snapshot. The
// two saved records come back unchanged; the third has no record any more, so
// its client reports it as an orphan, which is then deleted.
func TestHostVolumes_SnapshotRestore(t *testing.T) {
	node := clientNodes(t)[0]
	created := createVolume(t, admin(), "default", "it-snap-a-"+unique(), node.ID)
	dir := "/opt/it-snap-" + unique()
	mustExec(t, node.Service, "mkdir", "-p", dir)
	t.Cleanup(func() { _, _, _ = execIn(node.Service, "rm", "-rf", dir) })
	registered := registerVolume(t, "default", "it-snap-b-"+unique(), node.ID, dir)

	snap, err := admin().Operator().Snapshot(nil)
	must.NoError(t, err)
	saved, err := io.ReadAll(snap)
	must.NoError(t, snap.Close())
	must.NoError(t, err)
	must.Positive(t, len(saved))

	later := createVolume(t, admin(), "default", "it-snap-c-"+unique(), node.ID)
	must.True(t, dirExists(t, node.Service, later.HostPath))

	_, err = admin().Operator().SnapshotRestore(bytes.NewReader(saved), nil)
	must.NoError(t, err)
	waitClusterWhole(t)

	for _, want := range []*api.HostVolume{created, registered} {
		eventually(t, volumeTimeout, func() error {
			got, _, err := admin().HostVolumes().Info(want.ID, &api.QueryOptions{Namespace: "default"})
			if err != nil {
				return err
			}
			switch {
			case got.Name != want.Name, got.NodeID != want.NodeID, got.HostPath != want.HostPath,
				got.Origin != want.Origin, got.CreateIndex != want.CreateIndex:
				return fmt.Errorf("volume %s changed: %+v", want.ID, got)
			case got.State != api.HostVolumeStateReady:
				return fmt.Errorf("volume %s is %s", want.ID, got.State)
			}
			return nil
		})
	}
	eventually(t, volumeTimeout, func() error { return volumeGone("default", later.ID) })

	// The client still holds the third volume, which no record names now.
	eventually(t, volumeTimeout, func() error {
		orphans, _, err := admin().HostVolumes().ListOrphans(node.ID, &api.QueryOptions{Namespace: "*"})
		if err != nil {
			return err
		}
		for _, o := range orphans {
			if o.VolumeID == later.ID {
				return nil
			}
		}
		return fmt.Errorf("volume %s is not listed as an orphan", later.ID)
	})
	_, err = admin().HostVolumes().RemoveOrphan(node.ID, later.ID, api.HostVolumeOrphanModeDelete,
		&api.WriteOptions{Namespace: "default"})
	must.NoError(t, err)
	eventually(t, volumeTimeout, func() error {
		if dirExists(t, node.Service, later.HostPath) {
			return fmt.Errorf("orphan directory %s is still there", later.HostPath)
		}
		return nil
	})
}
