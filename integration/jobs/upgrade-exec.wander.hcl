# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# upgrade-exec -- exec tasks that only sleep, one per client
#
# Project: Wander
#
# Three exec tasks that need no volume and no image, so the rolling upgrade test
# can watch the exec driver's executors outlive the agent that started them.
# -------------------------------------------------------------------------------

job "upgrade-exec" {
  datacenters = ["dc1"]

  # ---------------------------------------------------------------------------
  # Task Group: app
  # ---------------------------------------------------------------------------

  group "app" {
    count = 3

    # --- one per client ---
    constraint {
      operator = "distinct_hosts"
      value    = "true"
    }

    # --- the scheduler replaces a lost alloc; the task is not restarted ---
    restart {
      attempts = 0
      mode     = "fail"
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

      resources {
        cpu    = 20
        memory = 32
      }
    }
  }
}
