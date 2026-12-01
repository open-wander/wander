# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

job "rehearsal" {
  datacenters = ["dc1"]

  group "app" {
    volume "data" {
      type            = "host"
      source          = "rehearsal-data"
      access_mode     = "single-node-writer"
      attachment_mode = "file-system"
    }

    restart {
      attempts = 0
      mode     = "fail"
    }

    task "check" {
      driver = "exec"

      config {
        command = "/bin/sh"
        args    = ["-c", "grep -qx rehearsal-marker /data/marker && echo marker-verified || exit 1; exec sleep 1000000"]
      }

      volume_mount {
        volume      = "data"
        destination = "/data"
      }

      resources {
        cpu    = 20
        memory = 32
      }
    }
  }
}
