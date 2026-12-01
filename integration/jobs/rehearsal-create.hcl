# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

name      = "rehearsal-disposable"
type      = "host"
plugin_id = "mkdir"
node_id   = "NODE_ID"

capability {
  access_mode     = "single-node-writer"
  attachment_mode = "file-system"
}
