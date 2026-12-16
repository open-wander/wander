// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package docker

import (
	"fmt"

	"github.com/open-wander/wander/client/lib/cgutil"
	"github.com/open-wander/wander/plugins/drivers"
	"github.com/open-wander/wander/plugins/drivers/utils"
)

// cgroupsUnmanaged reports whether the client cannot manage the cgroups that
// Docker creates: cgroups v2 with a non-root agent. The driver then leaves
// container cgroups to Docker. A non-root client manages no cpusets for any
// other driver either, so there is no partition for containers to break.
// It is a variable so tests can choose the mode.
var cgroupsUnmanaged = func() bool {
	return cgutil.UseV2 && !utils.IsUnixRoot()
}

// cpusetsManaged reports whether the driver places containers under the
// client's cgroup and keeps their cpusets in step with the scheduler.
func cpusetsManaged() bool {
	return cgutil.UseV2 && !cgroupsUnmanaged()
}

// checkCgroupSupport refuses a task that reserves CPU cores when the client
// cannot enforce the reservation.
func checkCgroupSupport(cfg *drivers.TaskConfig) error {
	if !cgroupsUnmanaged() || cfg.Resources == nil || cfg.Resources.LinuxResources == nil {
		return nil
	}
	if cfg.Resources.LinuxResources.CpusetCpus != "" {
		return fmt.Errorf("task reserves CPU cores, which the docker driver enforces only when the client runs as root on a cgroups v2 host")
	}
	return nil
}
