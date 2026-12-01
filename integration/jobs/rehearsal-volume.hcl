# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

name      = "rehearsal-data"
type      = "host"
node_id   = "NODE_ID"
host_path = "/srv/rehearsal-data"

capability {
  access_mode     = "single-node-writer"
  attachment_mode = "file-system"
}
