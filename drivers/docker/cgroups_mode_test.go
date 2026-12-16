// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package docker

import (
	"strings"
	"testing"

	"github.com/open-wander/wander/client/lib/cgutil"
	"github.com/open-wander/wander/client/testutil"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/plugins/drivers"
	"github.com/shoenig/test/must"
)

// setUnmanagedCgroups makes cgroupsUnmanaged report v for the length of the
// test. Tests that call it must not run in parallel.
func setUnmanagedCgroups(t *testing.T, v bool) {
	t.Helper()
	orig := cgroupsUnmanaged
	cgroupsUnmanaged = func() bool { return v }
	t.Cleanup(func() { cgroupsUnmanaged = orig })
}

func TestCgroupParent_Unmanaged(t *testing.T) {
	setUnmanagedCgroups(t, true)

	res := &drivers.Resources{LinuxResources: &drivers.LinuxResources{
		CpusetCgroupPath: "/sys/fs/cgroup/nomad.slice/share.slice",
	}}
	must.Eq(t, "", cgroupParent(res))
}

func TestCgroupParent_Managed(t *testing.T) {
	setUnmanagedCgroups(t, false)

	res := &drivers.Resources{LinuxResources: &drivers.LinuxResources{
		CpusetCgroupPath: "/sys/fs/cgroup/nomad.slice/share.slice",
	}}
	if cgutil.UseV2 {
		must.Eq(t, "nomad.slice", cgroupParent(res))
	} else {
		must.Eq(t, "", cgroupParent(res))
	}
}

func TestCpusetsManaged(t *testing.T) {
	setUnmanagedCgroups(t, true)
	must.False(t, cpusetsManaged())

	setUnmanagedCgroups(t, false)
	must.Eq(t, cgutil.UseV2, cpusetsManaged())
}

func TestCheckCgroupSupport(t *testing.T) {
	cores := &drivers.TaskConfig{Resources: &drivers.Resources{
		LinuxResources: &drivers.LinuxResources{CpusetCpus: "2,3"},
	}}
	shared := &drivers.TaskConfig{Resources: &drivers.Resources{
		LinuxResources: &drivers.LinuxResources{CpusetCgroupPath: "/sys/fs/cgroup/nomad.slice/share.slice"},
	}}
	noLinux := &drivers.TaskConfig{Resources: &drivers.Resources{}}
	noResources := &drivers.TaskConfig{}

	cases := []struct {
		name      string
		unmanaged bool
		cfg       *drivers.TaskConfig
		wantErr   bool
	}{
		{"unmanaged with reserved cores", true, cores, true},
		{"unmanaged without reserved cores", true, shared, false},
		{"unmanaged without linux resources", true, noLinux, false},
		{"unmanaged without resources", true, noResources, false},
		{"managed with reserved cores", false, cores, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setUnmanagedCgroups(t, tc.unmanaged)
			err := checkCgroupSupport(tc.cfg)
			if !tc.wantErr {
				must.NoError(t, err)
				return
			}
			must.Error(t, err)
			must.True(t, strings.Contains(err.Error(), "reserves CPU cores"))
			must.True(t, strings.Contains(err.Error(), "root"))
		})
	}
}

// A task that reserves cores is refused before the driver contacts Docker.
func TestStartTask_RefusesCoresWhenUnmanaged(t *testing.T) {
	setUnmanagedCgroups(t, true)

	d := NewDockerDriver(t.Context(), testlog.HCLogger(t)).(*Driver)
	cfg := &drivers.TaskConfig{
		ID:   "refuse-cores",
		Name: "refuse-cores",
		Resources: &drivers.Resources{
			NomadResources: basicResources.NomadResources,
			LinuxResources: &drivers.LinuxResources{CpusetCpus: "1"},
		},
	}
	must.NoError(t, cfg.EncodeConcreteDriverConfig(&TaskConfig{Image: "busybox:1"}))

	_, _, err := d.StartTask(cfg)
	must.Error(t, err)
	must.True(t, strings.Contains(err.Error(), "reserves CPU cores"))
}

// With cgroups unmanaged the driver stays enabled instead of reporting that
// it must run as root.
func TestDockerDriver_Fingerprint_Unmanaged(t *testing.T) {
	testutil.DockerCompatible(t)
	setUnmanagedCgroups(t, true)

	d := NewDockerDriver(t.Context(), testlog.HCLogger(t)).(*Driver)
	fp := d.buildFingerprint()
	must.Eq(t, drivers.HealthStateHealthy, fp.Health)
	must.NotEq(t, drivers.DriverRequiresRootMessage, fp.HealthDescription)
}
