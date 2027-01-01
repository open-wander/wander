# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# system-deploy -- a system job that rolls out through deployments
#
# Project: Wander
#
# One exec task per client that only sleeps. The release variable is written
# into the task's environment, so registering the job with a new release is a
# destructive update that the job's deployment rolls out node by node.
# -------------------------------------------------------------------------------

variable "release" {
  type = string
}

job "system-deploy" {
  datacenters = ["dc1"]
  type        = "system"

  # ---------------------------------------------------------------------------
  # Task Group: app
  # ---------------------------------------------------------------------------

  group "app" {
    # --- one node at a time, healthy once running for a second ---
    update {
      max_parallel      = 1
      min_healthy_time  = "1s"
      healthy_deadline  = "1m"
      progress_deadline = "2m"
    }

    # -------------------------------------------------------------------------
    # Task: sleep
    # -------------------------------------------------------------------------

    task "sleep" {
      driver = "exec"

      config {
        command = "/bin/sleep"
        args    = ["infinity"]
      }

      env {
        RELEASE = var.release
      }

      resources {
        cpu    = 20
        memory = 32
      }
    }
  }
}
