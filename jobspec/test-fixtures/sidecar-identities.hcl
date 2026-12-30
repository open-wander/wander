# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

job "sidecar_identities" {
  group "api" {
    network {
      mode = "bridge"
    }

    service {
      name = "api"
      port = "9001"

      connect {
        sidecar_service {}

        sidecar_task {
          user = "envoy"

          identity {
            env = true
          }

          identity {
            name = "billing"
            aud  = ["billing.example"]
            ttl  = "1h"
            file = true
          }

          identity {
            name = "audit"
            aud  = ["audit.example"]
            ttl  = "30m"
          }
        }
      }
    }

    task "api" {
      driver = "docker"
    }
  }
}
