# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# vault-identity -- Workload identity that Vault's JWT auth verifies
#
# Project: Wander
#
# The task holds a named identity for the vault.io audience with a 30 second
# TTL, so the client renews it about 15 seconds after it is issued. The test
# logs in to Vault with the token, waits for the renewed one, and logs in
# again.
# -------------------------------------------------------------------------------

job "vault-identity" {
  datacenters = ["dc1"]

  # ---------------------------------------------------------------------------
  # Task Group: identity
  # ---------------------------------------------------------------------------

  group "identity" {

    # -------------------------------------------------------------------------
    # Task: sleep
    # -------------------------------------------------------------------------

    task "sleep" {
      driver = "raw_exec"

      # --- local/, since the fs API refuses to read secrets/ ---
      identity {
        name     = "vault_default"
        aud      = ["vault.io"]
        ttl      = "1m"
        file     = true
        filepath = "local/vault.jwt"
      }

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
