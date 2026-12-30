# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# client.hcl -- Wander client agent config for the integration cluster
#
# Project: Wander
#
# Clients have no servers list: they discover the servers through the local
# Consul agent (consul.client_auto_join, default true). docker, exec and
# raw_exec are enabled, bridge networking uses the Debian CNI plugins, and
# templates read Vault with the task tokens the servers derive or the tasks
# log in for. Client 3 adds client-openbao.hcl, which points it at OpenBao;
# meta.vault_backend says which one a client uses. ACLs are on for the servers
# only: the tests that need them go through the servers, and a client with
# ACLs off keeps its health and metrics endpoints open to the container's own
# curl.
# -------------------------------------------------------------------------------

datacenter = "dc1"
region     = "global"
data_dir   = "/var/lib/wander"
bind_addr  = "0.0.0.0"
log_level  = "INFO"

# --- explicit: docker0 and the CNI bridge confuse GetPrivateIP ---
advertise {
  http = "{{ GetInterfaceIP \"eth0\" }}"
  rpc  = "{{ GetInterfaceIP \"eth0\" }}"
  serf = "{{ GetInterfaceIP \"eth0\" }}"
}

client {
  enabled           = true
  network_interface = "eth0"
  cni_path          = "/usr/lib/cni"

  # --- the two must differ; the tests look for volumes under the first ---
  host_volumes_dir       = "/var/lib/wander/host_volumes"
  host_volume_plugin_dir = "/var/lib/wander/host_volume_plugins"

  # --- the node image installs the wander-it secrets plugin under it ---
  common_plugin_dir = "/usr/local/lib/wander/plugins"

  # --- client-openbao.hcl overrides this on client 3 ---
  meta {
    vault_backend = "vault"
  }

  # --- templates in tasks without a Consul token read with the client's ---
  template {
    use_client_consul_token = true
  }
}

# --- the host volume tests read the plugin operation counter from here ---
telemetry {
  prometheus_metrics = true
}

plugin "raw_exec" {
  config {
    enabled = true
  }
}

# --- consul-init creates this token with the narrow wander-client policy ---
consul {
  address = "127.0.0.1:8500"
  token   = "00000000-0000-4000-8000-000000000002"
}

vault {
  enabled = true
  address = "http://10.77.0.20:8200"
}

# --- a test cluster is not an installation, so the update service never sees it ---
disable_update_check = true
