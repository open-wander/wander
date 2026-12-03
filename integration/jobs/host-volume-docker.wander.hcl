# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# host-volume-docker -- a docker task that mounts a dynamic host volume at /data
#
# Project: Wander
#
# The image is built on the client by the test from the node's own shell and
# libraries (docker import), so nothing is pulled. The test sets the image, the
# volume's source and the shell script the task runs; the script ends in
# `exec sleep` so the alloc stays running.
# -------------------------------------------------------------------------------

variable "image" {
  type = string
}

variable "source" {
  type = string
}

variable "script" {
  type = string
}

job "host-volume-docker" {
  datacenters = ["dc1"]

  group "app" {
    volume "data" {
      type   = "host"
      source = var.source
    }

    restart {
      attempts = 0
      mode     = "fail"
    }

    task "run" {
      driver = "docker"

      config {
        image      = var.image
        force_pull = false
        command    = "/bin/sh"
        args       = ["-c", var.script]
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
