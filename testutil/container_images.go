// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package testutil

import (
	"os"
	"runtime"
)

const (
	// BusyboxImageEnvName is always used, if set, by TestBusyboxImage()
	BusyboxImageEnvName = "BUSYBOX_IMAGE"
)

// TestDockerImage returns the full Docker Hub reference of a test image. The
// registry is always named because podman does not assume docker.io.
func TestDockerImage(name, tag string) string {
	return "docker.io/" + name + ":" + tag
}

func TestBusyboxImage() string {
	// if env is set, use it verbatim
	if img, ok := os.LookupEnv(BusyboxImageEnvName); ok {
		return img
	}

	// otherwise, figure it out
	name := "busybox"
	tag := "1"
	if runtime.GOOS == "windows" {
		// this image is maintained in https://github.com/hashicorp/busybox-windows
		name = "hashicorpdev/busybox-windows"
		tag = "server2016-0.1"
	}
	return TestDockerImage(name, tag)
}
