# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# consul-connect -- two Connect services talking through their sidecars
#
# Project: Wander
#
# it-api serves a page with busybox httpd; it-web fetches it every two seconds
# through its it-api upstream and writes what it got to local/out.txt. Both
# services log in to Consul, so their sidecars bootstrap with the services'
# own tokens. Consul denies by default, so the fetch only works once the test
# allows it-web to reach it-api. Envoy is the newest version Consul 2.1.0
# supports; both images are pinned by digest.
# -------------------------------------------------------------------------------

locals {
  envoy   = "envoyproxy/envoy:v1.39.1@sha256:57e14a549d7bd43c8d3f6d03e8cfa653e037d4b38e133acd9b54f38c524401b4"
  busybox = "busybox:1.37.0@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"
}

job "consul-connect" {
  datacenters = ["dc1"]

  # ---------------------------------------------------------------------------
  # Task Group: api
  # ---------------------------------------------------------------------------

  group "api" {
    network {
      mode = "bridge"
    }

    service {
      name = "it-api"
      port = "8080"

      connect {
        sidecar_service {}

        sidecar_task {
          config {
            image = local.envoy
          }
        }
      }
    }

    # -------------------------------------------------------------------------
    # Task: httpd
    # -------------------------------------------------------------------------

    task "httpd" {
      driver = "docker"

      config {
        image   = local.busybox
        command = "httpd"
        args    = ["-f", "-p", "127.0.0.1:8080", "-h", "/local"]
      }

      template {
        data        = "it-api says hello\n"
        destination = "local/index.html"
      }

      resources {
        cpu    = 20
        memory = 32
      }
    }
  }

  # ---------------------------------------------------------------------------
  # Task Group: web
  # ---------------------------------------------------------------------------

  group "web" {
    network {
      mode = "bridge"
    }

    service {
      name = "it-web"
      port = "8081"

      connect {
        sidecar_service {
          proxy {
            upstreams {
              destination_name = "it-api"
              local_bind_port  = 9090
            }
          }
        }

        sidecar_task {
          config {
            image = local.envoy
          }
        }
      }
    }

    # -------------------------------------------------------------------------
    # Task: fetch
    # -------------------------------------------------------------------------

    task "fetch" {
      driver = "docker"

      config {
        image   = local.busybox
        command = "sh"
        args = ["-c", <<EOT
while true; do
  wget -q -O /local/out.tmp http://127.0.0.1:9090/ && mv /local/out.tmp /local/out.txt
  sleep 2
done
EOT
        ]
      }

      resources {
        cpu    = 20
        memory = 32
      }
    }
  }
}
