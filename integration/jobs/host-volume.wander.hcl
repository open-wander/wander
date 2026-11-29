# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# host-volume -- an exec task that mounts a dynamic host volume at /data
#
# Project: Wander
#
# The exec driver mounts the volume with its chroot, pulls no image and, unlike
# raw_exec, accepts volume_mount. The test sets the volume's source, whether it
# is sticky or read-only, and the shell script the task runs; the script ends
# in `exec sleep` so the alloc stays running. The ID, name and namespace are
# replaced by the test, so one file runs several jobs at once.
# -------------------------------------------------------------------------------

variable "source" {
  type = string
}

variable "script" {
  type = string
}

variable "sticky" {
  type    = string
  default = "false"
}

variable "read_only" {
  type    = string
  default = "false"
}

# --- empty keeps the default access mode; a read-only mount needs
# single-node-reader-only, which the volume must also list ---
variable "access_mode" {
  type    = string
  default = ""
}

job "host-volume" {
  datacenters = ["dc1"]

  # ---------------------------------------------------------------------------
  # Task Group: app
  # ---------------------------------------------------------------------------

  group "app" {
    volume "data" {
      type      = "host"
      source    = var.source
      sticky    = var.sticky == "true"
      read_only = var.read_only == "true"

      access_mode = var.access_mode
    }

    # --- the alloc is replaced by the scheduler, not restarted in place ---
    restart {
      attempts = 0
      mode     = "fail"
    }

    # -------------------------------------------------------------------------
    # Task: run
    # -------------------------------------------------------------------------

    task "run" {
      driver = "exec"

      config {
        command = "/bin/sh"
        args    = ["-c", var.script]
      }

      volume_mount {
        volume      = "data"
        destination = "/data"
        read_only   = var.read_only == "true"
      }

      resources {
        cpu    = 20
        memory = 32
      }
    }
  }
}
