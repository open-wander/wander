# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# client-host-volumes.hcl -- the host volume settings Wander 0.1.2 adds
#
# Project: Wander
#
# The two directories of client.hcl, in their own file. The upgrade test copies
# it into /etc/wander when it upgrades a client, as an operator adds the
# settings with the new version; the agent merges every file in that directory.
# -------------------------------------------------------------------------------

client {
  # --- the two must differ; the tests look for volumes under the first ---
  host_volumes_dir       = "/var/lib/wander/host_volumes"
  host_volume_plugin_dir = "/var/lib/wander/host_volume_plugins"
}
