#!/bin/sh
# Copyright (c) Open Wander contributors
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# consul-init -- Creates the Wander clients' Consul token
#
# Project: Wander
#
# Writes the wander-client policy, the narrowest that still lets a client
# deregister its tasks' services, and a token for it with fixed IDs so
# config/client.hcl can stay static. Service write on every service is what
# deregistration needs, and it also lets the client register any service. The
# key read is for templates in tasks without a Consul token of their own,
# which client.hcl lets use this token. Every step is idempotent.
# -------------------------------------------------------------------------------

set -eu

export CONSUL_HTTP_ADDR=http://10.77.0.11:8500
export CONSUL_HTTP_TOKEN=00000000-0000-4000-8000-000000000001

readonly client_accessor=00000000-0000-4000-8000-000000000102
readonly client_secret=00000000-0000-4000-8000-000000000002

until consul acl token read -self >/dev/null 2>&1; do sleep 1; done

if ! consul acl policy read -name wander-client >/dev/null 2>&1; then
  consul acl policy create -name wander-client -rules - >/dev/null <<'EOF'
agent_prefix "" {
  policy = "read"
}
node_prefix "" {
  policy = "read"
}
service_prefix "" {
  policy = "write"
}
key_prefix "wander-it/" {
  policy = "read"
}
EOF
fi

if ! consul acl token read -id "$client_accessor" >/dev/null 2>&1; then
  consul acl token create -accessor "$client_accessor" -secret "$client_secret" \
    -policy-name wander-client -description "Wander clients" >/dev/null
fi

echo "consul-init: done"
