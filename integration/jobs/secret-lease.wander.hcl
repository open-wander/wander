# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# secret-lease -- a dynamic Vault secret whose lease the client keeps alive
#
# Project: Wander
#
# The task reads Wander ACL credentials from Vault's nomad secrets engine
# through a secret block, with the token the servers derive for it, and writes
# the credentials' accessor to local/accessor. The test checks that the lease
# outlives its TTL while the task runs, and is revoked once the job stops.
# -------------------------------------------------------------------------------

job "secret-lease" {
  datacenters = ["dc1"]

  # --- the servers derive from Vault, so not client 3, which uses OpenBao ---
  constraint {
    attribute = "${meta.vault_backend}"
    value     = "vault"
  }

  # ---------------------------------------------------------------------------
  # Task Group: lease
  # ---------------------------------------------------------------------------

  group "lease" {

    # -------------------------------------------------------------------------
    # Task: sleep
    # -------------------------------------------------------------------------

    task "sleep" {
      driver = "raw_exec"

      vault {
        policies    = ["wander-it-lease"]
        change_mode = "noop"
      }

      secret "creds" {
        provider = "vault"
        path     = "wander-it-dyn/creds/lease"
      }

      env {
        ACCESSOR = "${secret.creds.accessor_id}"
      }

      # --- local/, since the fs API refuses to read secrets/ ---
      config {
        command = "/bin/sh"
        args    = ["-c", "echo \"$ACCESSOR\" > local/accessor && exec /bin/sleep infinity"]
      }

      resources {
        cpu    = 20
        memory = 16
      }
    }
  }
}
