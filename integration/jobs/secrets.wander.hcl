# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# secrets -- One secret from each provider, in env, driver config and a header
#
# Project: Wander
#
# The task reads a Nomad Variable, a Vault KV v2 secret and a secret from the
# wander-it plugin. The plugin's env gets a Vault token the test stores in the
# variable, and the plugin hands it back, so the artifact reads the Vault
# secret with that token in a header. The task writes the values it was given
# to local/, which the fs API can read.
# -------------------------------------------------------------------------------

job "secrets" {
  datacenters = ["dc1"]

  # --- the vault provider reads Vault, so not client 3, which uses OpenBao ---
  constraint {
    attribute = "${meta.vault_backend}"
    value     = "vault"
  }

  # ---------------------------------------------------------------------------
  # Task Group: secrets
  # ---------------------------------------------------------------------------

  group "secrets" {

    # -------------------------------------------------------------------------
    # Task: sleep
    # -------------------------------------------------------------------------

    task "sleep" {
      driver = "raw_exec"

      vault {
        policies    = ["wander-it-read"]
        change_mode = "noop"
      }

      secret "app" {
        provider = "nomad"
        path     = "nomad/jobs/secrets"
      }

      secret "db" {
        provider = "vault"
        path     = "secret/data/wander-it/db"

        config {
          engine = "kv_v2"
        }
      }

      # --- fetched after app and db, so its env can use them ---
      secret "plug" {
        provider = "wander-it"
        path     = "token"

        env {
          VAULT_TOKEN = "${secret.app.vault_token}"
        }
      }

      env {
        APP_USER    = "${secret.app.user}"
        DB_PASSWORD = "${secret.db.password}"
        PLUG_VALUE  = "${secret.plug.value}"
      }

      # --- env.txt from the task's env, config.txt from the driver config ---
      config {
        command = "/bin/sh"
        args = [
          "-c",
          "printf 'user=%s password=%s plugin=%s' \"$APP_USER\" \"$DB_PASSWORD\" \"$PLUG_VALUE\" > local/env.txt; printf 'user=%s password=%s plugin=%s' '${secret.app.user}' '${secret.db.password}' '${secret.plug.value}' > local/config.txt; exec /bin/sleep infinity",
        ]
      }

      artifact {
        source      = "http://10.77.0.20:8200/v1/secret/data/wander-it/db"
        destination = "local/db.json"
        mode        = "file"

        headers {
          X-Vault-Token = "${secret.plug.vault_token}"
        }
      }

      resources {
        cpu    = 20
        memory = 16
      }
    }
  }
}
