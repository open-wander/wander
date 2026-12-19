# Copyright (c) Open Wander contributors.
# SPDX-License-Identifier: MPL-2.0

job "consul-identities" {
  group "g" {
    service {
      name = "group-svc"
      port = "http"

      identity {
        aud = ["consul.io"]
        ttl = "1h"
      }
    }

    task "t" {
      consul {
        namespace = "team"
      }

      service {
        name = "task-svc"

        identity {
          name = "custom"
          aud  = ["consul.io"]
          ttl  = "30m"
        }
      }
    }
  }
}
