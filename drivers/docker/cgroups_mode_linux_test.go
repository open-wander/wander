// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build linux

package docker

import (
	"testing"

	"github.com/open-wander/wander/client/lib/cgutil"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/shoenig/test/must"
)

func TestCpusetFixer_Start(t *testing.T) {
	setUnmanagedCgroups(t, true)
	d := NewDockerDriver(t.Context(), testlog.HCLogger(t)).(*Driver)
	cf := newCpusetFixer(d).(*cpusetFixer)
	cf.Start()
	must.False(t, cf.started)

	setUnmanagedCgroups(t, false)
	d = NewDockerDriver(t.Context(), testlog.HCLogger(t)).(*Driver)
	cf = newCpusetFixer(d).(*cpusetFixer)
	cf.Start()
	must.Eq(t, cgutil.UseV2, cf.started)
}
