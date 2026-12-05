// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Change Modes
//
// Project: Wander
//
// The change modes shared by blocks that replace a credential or file under a
// running task: Vault tokens, templates and workload identities.
// -------------------------------------------------------------------------------

package structs

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

// ChangeModeNoop leaves the task alone, ChangeModeRestart restarts it, and
// ChangeModeSignal sends it the block's change signal.
const (
	ChangeModeNoop    = "noop"
	ChangeModeRestart = "restart"
	ChangeModeSignal  = "signal"
)
