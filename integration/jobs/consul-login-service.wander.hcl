# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# consul-login-service -- a group service that logs in to Consul
#
# Project: Wander
#
# The servers give every Consul service an identity, so it-login-svc logs in
# with the services binding rule and registers with its own token. It has no
# check and no port, so it passes with nothing listening.
# -------------------------------------------------------------------------------

job "consul-login-service" {
  datacenters = ["dc1"]

  # ---------------------------------------------------------------------------
  # Task Group: svc
  # ---------------------------------------------------------------------------

  group "svc" {
    service {
      name = "it-login-svc"
      tags = ["wander-it"]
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
