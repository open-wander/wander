# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# consul-refused -- a task whose Consul login no binding rule matches
#
# Project: Wander
#
# The test runs this job outside the default namespace. The tasks binding rule
# only matches the default namespace, so Consul refuses the task's login with
# 403 and the task fails before it starts.
# -------------------------------------------------------------------------------

job "consul-refused" {
  datacenters = ["dc1"]

  # ---------------------------------------------------------------------------
  # Task Group: refused
  # ---------------------------------------------------------------------------

  group "refused" {
    consul {}

    # --- one failure is the whole test ---
    restart {
      attempts = 0
      mode     = "fail"
    }

    reschedule {
      attempts  = 0
      unlimited = false
    }

    # -------------------------------------------------------------------------
    # Task: sleep
    # -------------------------------------------------------------------------

    task "sleep" {
      driver = "raw_exec"

      config {
        command = "/bin/sleep"
        args    = ["infinity"]
      }

      resources {
        cpu    = 20
        memory = 16
      }
    }
  }
}
