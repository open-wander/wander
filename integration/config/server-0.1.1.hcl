# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# server-0.1.1.hcl -- server config that Wander 0.1.1 accepts, for the upgrade test
#
# Project: Wander
#
# server.hcl without oidc_issuer, which 0.1.1 rejects as an unexpected key. The
# upgrade test does not exercise workload identity discovery, so the servers
# keep this config after they are upgraded.
#
# Three servers bootstrap one Raft cluster with no server_join or retry_join.
# They find each other through the local Consul agent (consul.server_auto_join,
# default true), so a cluster that forms has exercised the Consul integration.
# Vault uses the token integration, the only one Wander has.
# -------------------------------------------------------------------------------

datacenter = "dc1"
region     = "global"
data_dir   = "/var/lib/wander"
bind_addr  = "0.0.0.0"
log_level  = "INFO"

# --- eth0, the compose network, on every node ---
advertise {
  http = "{{ GetInterfaceIP \"eth0\" }}"
  rpc  = "{{ GetInterfaceIP \"eth0\" }}"
  serf = "{{ GetInterfaceIP \"eth0\" }}"
}

server {
  enabled          = true
  bootstrap_expect = 3
}

# --- TestMain bootstraps the management token after the stack is up ---
acl {
  enabled = true
}

# --- Consul's management token; 0.1.1 has no Consul identities ---
consul {
  address = "127.0.0.1:8500"
  token   = "00000000-0000-4000-8000-000000000001"
}

# --- vault-init creates this token with a fixed ID ---
vault {
  enabled          = true
  address          = "http://10.77.0.20:8200"
  token            = "wander-it-server-token"
  create_from_role = "wander-cluster"
}

# --- a test cluster is not an installation, so the update service never sees it ---
disable_update_check = true
