# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# consul-task-template -- Consul KV rendered with the task's own Consul token
#
# Project: Wander
#
# The group's consul block gives the task a consul_default identity, which
# logs in to Consul with the nomad-default-tasks role. The template reads a
# key only that role can read, so the file renders with the task's token or
# not at all.
# -------------------------------------------------------------------------------

job "consul-task-template" {
  datacenters = ["dc1"]

  # ---------------------------------------------------------------------------
  # Task Group: render
  # ---------------------------------------------------------------------------

  group "render" {
    consul {}

    # -------------------------------------------------------------------------
    # Task: sleep
    # -------------------------------------------------------------------------

    task "sleep" {
      driver = "raw_exec"

      config {
        command = "/bin/sleep"
        args    = ["infinity"]
      }

      template {
        data        = <<EOT
message={{ key "wander-it-task/message" }}
EOT
        destination = "local/out.txt"
        change_mode = "noop"
      }

      resources {
        cpu    = 20
        memory = 16
      }
    }
  }
}
