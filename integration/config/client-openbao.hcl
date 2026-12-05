# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# client-openbao.hcl -- points client 3's Vault integration at OpenBao
#
# Project: Wander
#
# Mounted on client 3 as /etc/wander/openbao.hcl, which loads after
# agent.hcl, so these values override client.hcl's. Tasks log in to OpenBao's
# JWT auth at a mount other than the default jwt-nomad, which exercises
# jwt_auth_backend_path. Tokens the servers derive come from Vault, so jobs
# that use them stay off this client through meta.vault_backend.
# -------------------------------------------------------------------------------

client {
  meta {
    vault_backend = "openbao"
  }
}

vault {
  address               = "http://10.77.0.22:8200"
  jwt_auth_backend_path = "jwt-openbao"
}
