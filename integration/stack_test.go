// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Cluster Stack
//
// Project: Wander
//
// The stack the cluster suite runs against: compose.yml with the node image
// built around the checkout's binary. The rolling upgrade test has its own
// stack, in stack_upgrade_test.go, selected by the upgrade build tag, so the
// cluster suite never runs against a 0.1.1 cluster.
// -------------------------------------------------------------------------------

//go:build integration && !upgrade

package integration

import (
	"context"

	consulapi "github.com/hashicorp/consul/api"
)

const (
	// stackName is the Compose project name.
	stackName = "wander-integration"

	// stackNodeImage is the image compose.yml runs.
	stackNodeImage = nodeImage
)

// stackFiles are the Compose files of the stack, in merge order.
var stackFiles = []string{"compose.yml"}

// buildStackImages builds the images the stack runs.
func buildStackImages(ctx context.Context) error {
	return buildNodeImage(ctx)
}

// setupStackConsul sets up Consul logins before any job can need one.
func setupStackConsul(client *consulapi.Client) error {
	return setupConsulLogins(client)
}
