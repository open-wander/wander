# Copyright (c) Open Wander contributors.
# SPDX-License-Identifier: MPL-2.0

job "identities" {
  group "g" {
    task "t" {
      identity {
        env  = true
        file = true
      }

      identity {
        name        = "vault_default"
        aud         = ["vault.io"]
        ttl         = "1h"
        env         = true
        change_mode = "restart"
      }

      identity {
        name          = "reporter"
        aud           = ["reporter.example", "audit.example"]
        ttl           = "10m"
        file          = true
        filepath      = "local/reporter.jwt"
        change_mode   = "signal"
        change_signal = "SIGHUP"
      }
    }
  }
}
