// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"github.com/hashicorp/go-version"
	"github.com/open-wander/wander/nomad/structs"
)

// minWanderVersionJobUI is the first Wander version that knows the job ui
// block.
var minWanderVersionJobUI = version.Must(version.NewVersion("0.2.2"))

const jobErrUIVersionGate = "the job ui block needs every server to run Wander 0.2.2 or later"

// jobUsesUI reports whether the job carries a ui block. An empty block counts,
// because an older server would drop it all the same.
func jobUsesUI(job *structs.Job) bool {
	return job != nil && job.UI != nil
}
