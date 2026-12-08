// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Rolling Upgrade Stack
//
// Project: Wander
//
// The stack the rolling upgrade test runs against: compose.yml and
// compose.upgrade.yml with an image that holds the published 0.1.1 binary and
// the checkout's binary, started on 0.1.1. It has its own project name and
// image tag, so it never collides with the cluster suite's stack.
// -------------------------------------------------------------------------------

//go:build integration && upgrade

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	consulapi "github.com/hashicorp/consul/api"
	"github.com/testcontainers/testcontainers-go"
)

const (
	// stackName is the Compose project name.
	stackName = "wander-integration-upgrade"

	// stackNodeImage is the image compose.yml runs: nodeImage plus the 0.1.1
	// binary.
	stackNodeImage = nodeRepo + ":upgrade"

	// releaseBinary is the verified 0.1.1 binary, which `make
	// integration-upgrade-test` downloads and checks before the test starts.
	releaseBinary = "../pkg/integration/wander-0.1.1/bin/wander"
)

// stackFiles are the Compose files of the stack, in merge order.
var stackFiles = []string{"compose.yml", "compose.upgrade.yml"}

// buildStackImages builds the base node image around the checkout's binary,
// then the upgrade image on top of it.
func buildStackImages(ctx context.Context) error {
	if err := buildNodeImage(ctx); err != nil {
		return err
	}
	return buildUpgradeImage(ctx)
}

// setupStackConsul sets up no Consul logins. The auth method reads a server's
// JWKS, which 0.1.1 does not serve, and the upgraded servers keep
// server-0.1.1.hcl, which signs no Consul identities.
func setupStackConsul(*consulapi.Client) error {
	return nil
}

// buildUpgradeImage builds node/Dockerfile.upgrade around the 0.1.1 binary and
// tags it stackNodeImage.
func buildUpgradeImage(ctx context.Context) error {
	if _, err := os.Stat(releaseBinary); err != nil {
		return fmt.Errorf("no 0.1.1 binary at %s, fetch it with `make integration-upgrade-test`: %w", releaseBinary, err)
	}

	dir, err := os.MkdirTemp("", "wander-it-upgrade-")
	if err != nil {
		return fmt.Errorf("build context: %w", err)
	}
	defer os.RemoveAll(dir)

	files := map[string]string{
		"node/Dockerfile.upgrade": "Dockerfile",
		releaseBinary:             "wander-0.1.1",
	}
	for src, dst := range files {
		if err := copyExecutable(src, filepath.Join(dir, dst)); err != nil {
			return fmt.Errorf("build context: %w", err)
		}
	}

	provider, err := testcontainers.NewDockerProvider()
	if err != nil {
		return fmt.Errorf("docker provider: %w", err)
	}
	defer provider.Close()

	_, err = provider.BuildImage(ctx, &testcontainers.ContainerRequest{
		FromDockerfile: testcontainers.FromDockerfile{
			Context:   dir,
			Repo:      nodeRepo,
			Tag:       "upgrade",
			KeepImage: true,
		},
	})
	if err != nil {
		return fmt.Errorf("build %s: %w", stackNodeImage, err)
	}
	return nil
}
