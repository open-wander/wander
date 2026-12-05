# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# vault-login -- Vault or OpenBao login with the task's workload identity
#
# Project: Wander
#
# The client logs the task in to the JWT auth of the backend var.backend names
# with its vault_default identity and the wander-login role, and renders a KV
# v2 secret with the token. The identity has a 1 minute TTL, shorter than the
# role's 100 second token max TTL, so the client's second login, once the
# first token runs out, must use the renewed identity token.
# -------------------------------------------------------------------------------

variable "backend" {
  type        = string
  description = "meta.vault_backend of the client to run on: vault or openbao"
}

job "vault-login" {
  datacenters = ["dc1"]

  constraint {
    attribute = "${meta.vault_backend}"
    value     = var.backend
  }

  # ---------------------------------------------------------------------------
  # Task Group: login
  # ---------------------------------------------------------------------------

  group "login" {

    # -------------------------------------------------------------------------
    # Task: sleep
    # -------------------------------------------------------------------------

    task "sleep" {
      driver = "raw_exec"

      identity {
        name = "vault_default"
        aud  = ["vault.io"]
        ttl  = "1m"
      }

      vault {
        role        = "wander-login"
        change_mode = "noop"
      }

      config {
        command = "/bin/sleep"
        args    = ["infinity"]
      }

      # --- local/, since the fs API refuses to read secrets/ ---
      template {
        data        = <<EOT
password={{ with secret "secret/data/wander-it/db" }}{{ .Data.data.password }}{{ end }}
EOT
        destination = "local/db.env"
        change_mode = "noop"
      }

      resources {
        cpu    = 20
        memory = 16
      }
    }
  }
}
