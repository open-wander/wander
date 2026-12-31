// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Rolling Upgrade Stack
//
// Project: Wander
//
// The stack the rolling upgrade tests run against: compose.yml with an
// image that holds the binary of a published release and the checkout's
// binary, started on the release. UPGRADE_FROM names the release. A cluster that
// starts on 0.1.1 also needs compose.upgrade.yml, because 0.1.1 rejects keys of
// the current configs. The stack has its own project name and image tag, so it
// never collides with the cluster suite's stack.
// -------------------------------------------------------------------------------

//go:build integration && upgrade

package integration

import (
	"cmp"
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

	// stackNodeImage is the image compose.yml runs: nodeImage plus the
	// release's binary.
	stackNodeImage = nodeRepo + ":upgrade"

	// firstRelease is the only release that needs its own configs.
	firstRelease = "0.1.1"
)

// oldVersion is the release the cluster starts on.
var oldVersion = cmp.Or(os.Getenv("UPGRADE_FROM"), firstRelease)

// releaseBinary is the release's verified binary, which `make
// integration-upgrade-test` downloads and checks before the test starts.
var releaseBinary = "../pkg/integration/wander-" + oldVersion + "/bin/wander"

// stackFiles are the Compose files of the stack, in merge order.
var stackFiles = upgradeStackFiles()

func upgradeStackFiles() []string {
	if oldVersion == firstRelease {
		return []string{"compose.yml", "compose.upgrade.yml"}
	}
	return []string{"compose.yml"}
}

// buildStackImages builds the base node image around the checkout's binary,
// then the upgrade image on top of it.
func buildStackImages(ctx context.Context) error {
	if err := buildNodeImage(ctx); err != nil {
		return err
	}
	return buildUpgradeImage(ctx)
}

// setupStackConsul sets up Consul logins, except on 0.1.1. The auth method
// reads a server's JWKS, which 0.1.1 does not serve, and the upgraded servers
// keep server-0.1.1.hcl, which signs no Consul identities.
func setupStackConsul(client *consulapi.Client) error {
	if oldVersion == firstRelease {
		return nil
	}
	return setupConsulLogins(client)
}

// buildUpgradeImage builds node/Dockerfile.upgrade around the release's binary and
// tags it stackNodeImage.
func buildUpgradeImage(ctx context.Context) error {
	if _, err := os.Stat(releaseBinary); err != nil {
		return fmt.Errorf("no %s binary at %s, fetch it with `make integration-upgrade-test`: %w", oldVersion, releaseBinary, err)
	}

	dir, err := os.MkdirTemp("", "wander-it-upgrade-")
	if err != nil {
		return fmt.Errorf("build context: %w", err)
	}
	defer os.RemoveAll(dir)

	files := map[string]string{
		"node/Dockerfile.upgrade": "Dockerfile",
		releaseBinary:             "wander-release",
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
