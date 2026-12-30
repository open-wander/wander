# Workload Identity, Vault and Consul Login Operator Guide

This guide covers workload identities and logging tasks in to Vault, OpenBao
and Consul with them: the identity block, renewal, the published keys, the
Vault, OpenBao and Consul setup, the agent and job settings, moving jobs off
the token workflow and on to Consul identities, troubleshooting, and the
differences from Nomad.

Every task gets a signed identity token. A task can also ask for named
identities, each with an audience and an expiry, which another service, such
as Vault's, OpenBao's or Consul's JWT auth method, verifies against the keys
the servers publish. A task whose `vault` block has a `vault_default` identity
logs in with it and gets a Vault token, so the servers need no Vault token of
their own. A task with a `consul_default` identity, and a Consul service with
an identity, log in to Consul the same way.

The evidence for each rule below, and the places where Wander deliberately
differs from Nomad, are in the [workload identity plan](../plans/workload-identity.md).
[The compatibility matrix](../compatibility/workload-identity.json) maps each
behaviour to its evidence and tests.

## Read this first

1. **Upgrade every server before submitting a job with a named identity.**
   Such jobs, including jobs that get `vault_default` from
   `default_identity`, are refused until every server runs Wander 0.2.0 or
   later. Jobs with Consul identities, written in the job or added from
   `task_identity` or `service_identity`, are refused until every server runs
   Wander 0.3.0 or later.
2. **Upgrade the clients before moving jobs to the login.** An older client
   asks the servers to derive a token for a task that has a `vault_default`
   identity, the servers refuse, and the task fails.
3. **Set the same `oidc_issuer` on every server**, or none. Each server signs
   with its own setting, and a verifier that checks the issuer refuses tokens
   from a server that disagrees.
4. **If any job reads Consul in a template, set
   `use_client_consul_token = true` on the clients before upgrading them.**
   Templates in a task without a Consul token of its own no longer read with
   the client's token unless it is set. See
   [Move jobs to Consul identities](#move-jobs-to-consul-identities).

## Identities

### The default identity

Every task has a default identity. Its token has the audience
`nomadproject.io` and no expiry, and it is the only workload token Wander's
own API accepts, for the task API and the job's variables. An `identity`
block without a `name` controls how the task receives it:

```hcl
identity {
  env  = true
  file = true
}
```

`ttl` is not allowed on the default identity.

### Named identities

A named identity is for another service. It must set `aud`, and its `ttl` must
be at least one minute:

```hcl
identity {
  name        = "vault_default"
  aud         = ["vault.io"]
  ttl         = "1h"
  file        = true
  change_mode = "noop"
}
```

| Field | Meaning |
| --- | --- |
| `name` | Letters, digits, `-` and `_`, up to 128 characters, unique in the task. |
| `aud` | The audiences the token is for. Required. |
| `ttl` | How long each token is valid. At least `1m`. |
| `env` | Expose the token as `NOMAD_TOKEN_<name>`. |
| `file` | Write the token to `secrets/nomad_<name>.jwt`. |
| `filepath` | Write the token here instead, relative to the task directory. It cannot leave the task directory. |
| `change_mode` | What happens to the task when the token is renewed: `noop` (the default), `restart` or `signal`. |
| `change_signal` | The signal for `change_mode = "signal"`. |

`extra_claims` is not supported yet, and a job that sets it fails to parse.

The default identity's token reaches the task as `NOMAD_TOKEN` and
`secrets/nomad_token`.

A Connect `sidecar_task` accepts `identity` blocks too, since 0.4.0. They follow
the same rules and add to the identities the servers give the sidecar for Consul.
Use them when the sidecar authenticates to another service itself.

### Renewal

The client renews a named identity at about half its remaining lifetime,
through the servers, and applies its `change_mode`. Renewed tokens stay in the
client's state database and are never written to Raft. A task that reads its
token from the environment only sees a renewed token after a restart, so
`env = true` without `change_mode = "restart"` gets an admission warning.

### Claims

| Claim | Value |
| --- | --- |
| `sub` | `<region>:<namespace>:<job>:<group>:<task>:<identity name>`, with the service name in place of the task on a service's token |
| `aud` | The identity's audiences, always a JSON array |
| `exp` | `iat` plus the `ttl`, on named identities only |
| `iss` | The server's `oidc_issuer`, when it is set |
| `jti` | A new UUID for every token |
| `iat`, `nbf` | When the token was signed |
| `nomad_namespace`, `nomad_job_id`, `nomad_allocation_id`, `nomad_task` | The task the token belongs to |
| `nomad_service` | The service a Consul service identity belongs to, in place of `nomad_task` |
| `vault_role` | The task's `vault.role`, on its `vault_default` token, when set |

Tokens are signed with Ed25519, `alg` `EdDSA`.

## Publish the keys

Every server serves the public signing keys at `/.well-known/jwks.json`,
without a token, with `Cache-Control: max-age=3600`. With `oidc_issuer` set in
the `server` block, servers also serve OIDC discovery at
`/.well-known/openid-configuration`:

```hcl
server {
  enabled     = true
  oidc_issuer = "https://wander.example.com:4646"
}
```

A verifier that uses discovery must be able to reach `oidc_issuer`. Without
it, tokens carry no `iss` and discovery answers 404, but the JWKS still works.

A replacement key appears in the JWKS at half of
`root_key_rotation_threshold`, about 15 days early with the default 30 days,
and starts signing at the full threshold. A key that has stopped signing is
deleted only once no running allocation holds a token it signed and the
longest named-identity `ttl` has passed. `wander operator root keyring rotate`
signs with the new key at once, without that lead time, and deleting a key
that is still in use needs `-force`.

## Log tasks in to Vault or OpenBao

### Set up JWT auth

Mount the JWT auth method at `jwt-nomad`, the path clients use unless
`jwt_auth_backend_path` says otherwise, and point it at a server's JWKS. Vault
and OpenBao take the same commands; OpenBao's CLI is `bao` and reads
`BAO_ADDR`:

```shell
vault auth enable -path=jwt-nomad jwt

vault write auth/jwt-nomad/config \
  jwks_url="https://wander.example.com:4646/.well-known/jwks.json" \
  jwt_supported_algs="EdDSA"
```

`jwt_supported_algs` must include `EdDSA`. If Wander's HTTP API uses a private
certificate authority, add `jwks_ca_pem=@wander-ca.pem`. With `oidc_issuer`
set, `oidc_discovery_url` and `bound_issuer` can take the issuer instead.

If the agent sets `http_allowed_hosts`, list the name that the verifier uses in
these URLs. See [Allowed Host names](runbook.md#allowed-host-names).

Write a role for each job, or each group of jobs that share policies. This one
admits only the `web` job in the `default` namespace:

```shell
vault write auth/jwt-nomad/role/web - <<'EOF'
{
  "role_type": "jwt",
  "bound_audiences": ["vault.io"],
  "bound_claims": {
    "nomad_namespace": "default",
    "nomad_job_id": "web"
  },
  "user_claim": "sub",
  "claim_mappings": {
    "nomad_namespace": "nomad_namespace",
    "nomad_job_id": "nomad_job_id",
    "nomad_task": "nomad_task"
  },
  "token_type": "service",
  "token_policies": ["web-read"],
  "token_period": "30m"
}
EOF
```

`bound_audiences` must match the identity's `aud`. With `token_period`, the
client renews the token for as long as the task runs. With
`token_explicit_max_ttl` instead, the client logs in again each time the token
runs out.

### Configure the agents

Servers need the `vault` block enabled, and no token for tasks that log in.
`default_identity` adds a `vault_default` identity to every task that has a
`vault` block and no identity of that name, except a task that sets `policies`
and no `role`, which keeps the token workflow:

```hcl
vault {
  enabled = true
  address = "https://vault.example.com:8200"

  default_identity {
    aud = ["vault.io"]
    ttl = "1h"
  }
}
```

Clients log in, so they need the address and, if the mount is not
`jwt-nomad`, its path:

```hcl
vault {
  enabled               = true
  address               = "https://vault.example.com:8200"
  jwt_auth_backend_path = "jwt-nomad"
  create_from_role      = "web"
}
```

| Setting | Where | Meaning |
| --- | --- | --- |
| `default_identity` | servers | `aud`, `env`, `file` and `ttl` of the identity added to tasks with a `vault` block. `extra_claims` is refused. |
| `jwt_auth_backend_path` | clients | The JWT auth mount. Defaults to `jwt-nomad`. |
| `create_from_role` | both | On servers, the token role of the token workflow. On clients, the role a task logs in with when its `vault` block sets none. An agent that is both shares one value, and warns at start that the value must name a JWT auth role. |
| `token` | servers | The token workflow only. Tasks that log in do not need it. |
| `namespace` | clients | The Vault namespace for login and renewal. |

Servers apply a change to their `vault` block, such as a new
`default_identity` or a removed `token`, when they reload their configuration;
admission uses the new settings from then on. Clients read theirs, including
`jwt_auth_backend_path`, at startup, so a change needs a client restart. Jobs
registered before a change keep the
identity they were given until they are registered again.

### Write the job

```hcl
task "web" {
  vault {
    role        = "web"
    change_mode = "restart"
  }

  template {
    data        = <<EOT
{{ with secret "secret/data/web" }}{{ .Data.data.password }}{{ end }}
EOT
    destination = "secrets/web.env"
    env         = true
  }
}
```

With `default_identity` on the servers, the job needs no `identity` block.
Without it, declare one named `vault_default` with the audience the role
expects.

| Field | Meaning |
| --- | --- |
| `role` | The JWT auth role. When empty, the client's `create_from_role`, then the auth method's `default_role`. |
| `cluster` | Only `default`. Any other value is refused. |
| `allow_token_expiration` | Never renew the token; let it run out. |
| `env` | Expose the token as `VAULT_TOKEN`. |
| `disable_file` | Do not write `secrets/vault_token`. |
| `change_mode`, `change_signal` | What happens to the task when it gets a new Vault token: `noop`, `restart` or `signal`. |
| `namespace` | Sets `VAULT_NAMESPACE` and the namespace templates use. Login uses the client's namespace. |
| `policies` | The token workflow only. A task that logs in may not set it. |

### Which flow a task uses

A task logs in when, after admission, it has an identity named
`vault_default`, its own or one added from `default_identity`. The servers do
not add one to a task that sets `policies` and no `role`. Any other task with a
`vault` block uses the token workflow: it needs `policies` and the servers'
Vault token, and a `role` is an admission error. `policies` on a task that logs
in is an admission error too, so a job never changes flow without saying so.

`allow_unauthenticated` applies to the token workflow only. A task that logs in
needs no Vault token from whoever submits the job; what it can read is decided
by the role it logs in with. Bind each role to `nomad_namespace` and
`nomad_job_id`, as above, so that a job naming another job's role is refused at
login.

### What the client does

1. It waits for a usable `vault_default` token, one with more than 10 seconds
   left. While it waits, a task event says
   `Vault: waiting for a usable vault_default workload identity token`.
2. It logs in at `auth/<jwt_auth_backend_path>/login` with the token and the
   role, sending an empty role when none is set.
3. It writes the Vault token to `secrets/vault_token`, mode `0644`, unless
   `disable_file` is set, and to `VAULT_TOKEN` when `env` is set. A private
   copy, mode `0600`, lets it recover the token after a client restart.
4. It renews the token with an increment of 0, so Vault applies the role's
   own TTL, unless the token is a batch token, cannot be renewed, has no
   lease, or the task sets `allow_token_expiration`. A token that cannot be
   renewed, such as a batch token, is replaced by a new login once 70 to 73
   percent of its TTL has passed, and `change_mode` applies, unless the task
   sets `allow_token_expiration`. The Vault API's lifetime watcher picks that
   point, at random within the range so that tasks started together do not
   log in together, and the rest of the TTL leaves time to retry a failed
   login. With `change_mode = "restart"`, a task whose role issues 1h batch
   tokens therefore restarts about every 43 minutes.
5. When renewal fails, it logs in again with the task's current identity
   token, writes the new Vault token, and applies `change_mode`.
6. After a client restart, it looks the recovered token up and keeps it if
   Vault still knows it, or logs in again if not. While Vault cannot be
   reached it keeps trying the lookup. When it replaces the token of a task
   that is still running, it applies `change_mode`.
7. When the task stops, it sends Vault nothing. The token runs out on its own.

A login Vault refuses, such as an unknown role or a wrong audience, kills the
task as failed. When Vault cannot be reached or is rate limiting, the client
waits and tries again.

## Move from the token workflow

Both flows run side by side, so jobs move one at a time.

1. Upgrade the servers and then the clients.
2. Set up JWT auth as above, with a role for each job that grants the
   policies its `policies` lists today.
3. Set `default_identity` on the servers, beside their `token`. Jobs that set
   `policies` and no `role` keep the token workflow, so nothing changes for
   them.
4. Move a job: replace `policies` with `role` and register it again. A change
   to the `vault` block replaces the job's allocations, and the new ones log
   in.
5. Repeat for each job. Once no job sets `policies`, remove the servers'
   `token` and reload them. A server that gets its token from the
   `VAULT_TOKEN` environment variable reads it again on reload, so unset the
   variable as well and restart that server instead. A job that still sets
   `policies` is then refused at registration.

## Log tasks and services in to Consul

A task covered by a `consul` block, and every Consul service, gets an identity
for Consul and logs in to Consul's JWT auth method with it. The task's token
reads Consul for the task and its templates; a service's token registers the
service, its checks and its Connect sidecar. The servers need no Consul token
that can create tokens.

### Set up Consul

Create a JWT auth method, named `nomad-workloads` unless the clients say
otherwise, that reads a server's JWKS:

```shell
cat > nomad-workloads.json <<'EOF'
{
  "JWKSURL": "https://wander.example.com:4646/.well-known/jwks.json",
  "BoundAudiences": ["consul.io"],
  "ClaimMappings": {
    "nomad_namespace": "nomad_namespace",
    "nomad_job_id": "nomad_job_id",
    "nomad_task": "nomad_task",
    "nomad_service": "nomad_service"
  }
}
EOF

consul acl auth-method create -type jwt -name nomad-workloads \
  -config @nomad-workloads.json
```

- `BoundAudiences` must match the `aud` of the servers' `task_identity` and
  `service_identity`. If Wander's HTTP API uses a private certificate
  authority, add `JWKSCACert`.
- **Leave `JWTSupportedAlgs` unset.** Consul refuses `EdDSA` in that list, but
  does not check the list at login, so Wander's `EdDSA` tokens log in only
  while it is empty. The integration suite pins the Consul version this was
  checked against.
- **Do not set `MaxTokenTTL`.** A client logs in once per allocation and never
  replaces a token that expires.
- Keep the default `TokenLocality`, local: the tokens are only used in the
  client's own datacenter.

Two binding rules turn a login into a token. A service gets a service identity
for its own name, which lets it register itself and its sidecar and nothing
else. A task gets a role for its namespace:

```shell
consul acl binding-rule create -method nomad-workloads \
  -bind-type service -bind-name '${value.nomad_service}' \
  -selector '"nomad_service" in value'

consul acl binding-rule create -method nomad-workloads \
  -bind-type role -bind-name 'nomad-${value.nomad_namespace}-tasks' \
  -selector '"nomad_service" not in value'
```

A task token never carries `nomad_service`, and a service token never carries
`nomad_task`, so each login matches one rule. Write the role, with a policy for
what tasks in that namespace may read:

```shell
consul acl policy create -name nomad-default-tasks -rules - <<'EOF'
key_prefix "web/" {
  policy = "read"
}
service_prefix "" {
  policy = "read"
}
EOF

consul acl role create -name nomad-default-tasks -policy-name nomad-default-tasks
```

A login that no binding rule matches is refused with 403, and the task fails.
Bind on `nomad_job_id` as well, in the selector or in a role per job, when jobs
in one namespace must not share what they read.

The clients' own token registers the agent, deregisters services and, with
`use_client_consul_token`, reads for templates in tasks without a token. This is
the narrowest policy that still lets a client deregister its tasks' services:

```hcl
agent_prefix "" {
  policy = "read"
}
node_prefix "" {
  policy = "read"
}
service_prefix "" {
  policy = "write"
}
```

Deregistration needs `service:write` on every service a client might run, and
that also lets the client register any service. Service tokens stop one job
from registering as another; they do not stop a client that holds this token.

A terminating gateway's token needs `service:write` on every service linked to
the gateway, which a service identity does not give, so Consul refuses the
gateway's certificates for those services. Give the gateway's service a role
as well:

```shell
consul acl policy create -name billing-gateway-links -rules - <<'EOF'
service "billing-db" {
  policy = "write"
}
EOF

consul acl role create -name billing-gateway -policy-name billing-gateway-links

consul acl binding-rule create -method nomad-workloads \
  -bind-type role -bind-name billing-gateway \
  -selector 'value.nomad_service == "billing-gateway"'
```

### Configure the agents

Servers add the identities at job submission:

```hcl
consul {
  task_identity {
    aud = ["consul.io"]
    ttl = "1h"
  }

  service_identity {
    aud = ["consul.io"]
    ttl = "1h"
  }
}
```

Clients name the auth methods, which default to `nomad-workloads`, and decide
whether templates in tasks without a Consul token may read with the client's
own token:

```hcl
consul {
  task_auth_method    = "nomad-workloads"
  service_auth_method = "nomad-workloads"
}

client {
  template {
    use_client_consul_token = false
  }
}
```

| Setting | Where | Meaning |
| --- | --- | --- |
| `task_identity` | servers | `aud`, `env`, `file` and `ttl` of the `consul_default` identity added to tasks covered by a `consul` block. `extra_claims` is refused. |
| `service_identity` | servers | `aud` and `ttl` of the identity added to every Consul service without one. `env` and `file` are ignored. |
| `task_auth_method` | clients | The auth method tasks log in with. Defaults to `nomad-workloads`. |
| `service_auth_method` | clients | The auth method services log in with. Defaults to `nomad-workloads`. |
| `client.template.use_client_consul_token` | clients | Templates in a task without a Consul token read with the client's token. Defaults to false. |

Servers apply a change to `task_identity` or `service_identity` when they
reload, to jobs registered from then on. Running allocations keep the
identities they were signed with. Clients read their settings at startup.

### Write the job

```hcl
group "web" {
  consul {}

  service {
    name = "web"
    port = "http"
  }

  task "web" {
    template {
      data        = <<EOT
{{ key "web/config" }}
EOT
      destination = "local/config"
    }
  }
}
```

- A group `consul` block covers every task in the group, including Connect
  sidecars, gateways and lifecycle tasks. A task `consul` block covers that
  task only. Each covered task gets an identity named `consul_default`.
- A task with its own `identity { name = "consul_default" }` logs in whether a
  `consul` block covers it or not, and its identity wins over `task_identity`.
- A task whose only use of Consul is a `template` gets no identity.
- Every Consul service gets an identity, named
  `consul-service_<service>-<port label>` for a group service and
  `consul-service_<task>-<service>-<port label>` for a task service. A service
  without a port label keeps the trailing `-`. A service's own `identity`
  block keeps its `aud` and `ttl` and gets the same name.
- A service whose name is interpolated, such as `${NOMAD_JOB_NAME}-web`, keeps
  its identity in the job but does not log in: its identity is signed before
  the client knows the name. It registers with the client's token.

### What the client does

1. When the allocation starts, before any service registers, it logs in every
   covered task and every service with an identity, poststart tasks included.
   It waits for a usable identity token first; while it waits, a task event
   says `Consul: waiting for a usable consul_default workload identity token`.
2. It sends `POST /v1/acl/login` with the auth method, the identity token, and
   meta `node_id` and `requested_by`, which is `nomad_task_<task>` or
   `nomad_service_<service>`. The request carries no Consul token.
3. When Consul cannot be reached, rate limits, or answers with a 5xx, it waits
   and tries again, and the allocation stays pending. Consul answers a bad
   signature, an unknown key, a wrong audience or an expired token with 500,
   so those are retried too. The first failure in a run of retries gives a
   task event `Consul: failed to log in, retrying: ...`.
4. Any other 4xx is a refusal. A refused task fails with
   `Consul: login refused: auth method "<name>": ...`. A refused service fails
   the allocation, naming the service.
5. A task's token goes to `secrets/consul_token`, mode `0640` and owned by the
   task's user, and to `CONSUL_TOKEN` and `CONSUL_HTTP_TOKEN`. The task's
   templates read Consul with it.
6. Templates in a task without a token read with the client's token only when
   `use_client_consul_token` is set. Otherwise they send `invalid-token`,
   Consul refuses the reads, and the task waits on its template.
7. A service registers itself, its checks and its sidecar with its own token,
   and script and TTL check updates use it too. Deregistration uses the
   client's token, so it still works after logout. When Consul refuses a
   registration, a task event says
   `Consul refused to register service "<name>": ...`, once per run of
   refusals, to the task for a task service and to every task in the group for
   a group service. The registration is tried again at the next sync.
8. A Connect sidecar or gateway gets its service's token in `secrets/si_token`,
   mode `0440`, and the servers derive no SI token for it. Connect services
   without an identity still get SI tokens. The Envoy bootstrap reads the
   token with `-token-file` and runs with only the group's `NOMAD_*`
   variables and the Consul TLS, namespace and `CONSUL_HTTP_AUTH` settings. A
   proxy without a token of its own also gets the client's `CONSUL_HTTP_TOKEN`
   and `CONSUL_HTTP_TOKEN_FILE` from its environment. The saved
   `.envoy_bootstrap.env` leaves out `CONSUL_HTTP_AUTH` and those two. A proxy
   whose service logged in gets its token and bootstrap written again at every
   start, so a new login after a client restart reaches Envoy when it next
   restarts.
9. A task logs in once per allocation. A task restart, an identity renewal or
   a client restart does not log it in again, and tokens are never renewed.
10. After a client restart, it checks each saved token with
    `GET /v1/acl/token/self`. A token Consul no longer holds is replaced by a
    new login; while Consul cannot be reached, the token is kept.
11. When the allocation stops, its services are deregistered, and once its
    tasks are killed every token of the allocation is logged out. A failed
    logout is logged with the token's accessor ID.

### Clean up after a lost client

A client that is gone for good cannot log its tokens out, and the servers do
not delete them. List the auth method's tokens through the API, since
`consul acl token list` cannot filter by auth method, and delete those whose
description holds the lost node's ID:

```shell
curl -s -H "X-Consul-Token: $CONSUL_HTTP_TOKEN" \
  "$CONSUL_HTTP_ADDR/v1/acl/tokens?authmethod=nomad-workloads" |
  jq -r --arg node "<node ID>" \
    '.[] | select(.Description | contains($node)) | .AccessorID' |
  xargs -n 1 consul acl token delete -id
```

### Move jobs to Consul identities

1. **If any job reads Consul in a template, set
   `use_client_consul_token = true` on the clients before upgrading them.**
   Without it, a running task that reads Consul in a template keeps its last
   render, but the client neither watches the task nor registers its services
   again, and with a `consul_retry` attempts limit the task is killed once the
   retries run out. To recover a client upgraded without it, set
   `use_client_consul_token = true` and restart the client, so the restored
   templates render with the client's token.
2. Upgrade the servers, then the clients. A client from an earlier release
   ignores Consul identities and registers services with its own Consul token.
3. Set up Consul as above.
4. Add `task_identity` and `service_identity` to the servers and reload them.
5. Register each job again with a CLI from this release; earlier CLIs send an
   empty `consul` block in every group, which gives every task a Consul
   login. Its services get identities and log in. Add a
   `consul` block to the groups or tasks whose templates read Consul; that
   replaces their allocations, and the new ones log in.
6. Once every job that reads Consul in a template has a `consul` block, set
   `use_client_consul_token = false` and restart the clients.

## Troubleshooting

| Symptom | Cause |
| --- | --- |
| Event `Vault: waiting for a usable vault_default workload identity token` | The identity expired and has not been renewed yet. Check that the client can reach the servers. |
| Task killed with `Vault: failed to log in with workload identity` and `invalid audience (aud) claim` | The role's `bound_audiences` do not include the identity's `aud`. |
| Task killed with `Vault: renewal could not start for 5 new Vault tokens in a row` | Vault refuses renew-self for the role's tokens, for example because the role sets `token_no_default_policy` and its policies do not allow `auth/token/renew-self`. Earlier events give Vault's error. |
| Task killed with `role "..." could not be found` | The job's `role`, or the client's `create_from_role`, does not exist at the client's `jwt_auth_backend_path`. |
| Login refused because of the signing algorithm | The auth method's `jwt_supported_algs` does not include `EdDSA`. |
| Admission error naming `vault_default` and `default_identity` | The task has `role` but no `vault_default` identity, and the servers set no `default_identity`. |
| Admission error `logs in with its vault_default identity, so it cannot set Vault policies` | The task sets `policies` beside a `role` or its own `vault_default` identity. Remove `policies`; the role grants them. |
| Admission error `sets Vault policies, so it uses the token workflow, but this server has no Vault token` | The servers have `default_identity` but no `token`. Replace the task's `policies` with a `role`. |
| Admission error `Vault "<cluster>" not enabled but used in the job` | The servers' `vault` block is not enabled, or the job names a `cluster` other than `default`. |
| Admission error `has no vault_default identity, and this server has no Vault token for the token workflow` | A task on the token workflow, on servers without a Vault `token`. Move the job to the login, or give the servers a token. |
| A new Vault token each time the role's max TTL passes | The role has `token_explicit_max_ttl` and no `token_period`; the client logs in again as designed. |
| Admission error `workload identities for Consul refused` | A server of the region runs a release before Wander 0.3.0. Upgrade it, then register the job again. |
| Task fails with `Consul: login refused: auth method "...": Unexpected response code: 403` | No binding rule matches the token's claims, or the rule's role does not exist. |
| Allocation pending, event `Consul: failed to log in, retrying` with a 500 | Consul cannot verify the token: a wrong `BoundAudiences`, a JWKS it cannot reach, or `JWTSupportedAlgs` set. |
| Task pending on its template, Consul refusing the reads | The task has no Consul token and the client does not set `use_client_consul_token`. Add a `consul` block, or set it. |
| Event `Consul refused to register service "..."` | The service registers with a token that may not write it, such as a binding rule that does not give the service its own name. |
| A terminating gateway cannot get certificates for its linked services | Its token lacks `service:write` on them; give its service a role as shown above. |

## Differences from Nomad

The [plan's implementation boundary](../plans/workload-identity.md#implementation-boundary)
lists them all. The ones an operator notices:

- Tokens are signed with `EdDSA` only, and `aud` is always an array.
- A named identity must set `aud`, its `ttl` must be at least one minute, and
  duplicate names or a `filepath` outside the task directory are errors.
- Only the default identity authenticates to Wander's API.
- A failed Vault renewal leads to a new login, not a killed task.
- A recovered Vault token is checked with lookup-self after a client restart,
  so a batch token is kept rather than renewed and refused.
- A task that sets `policies` and no `role` keeps the token workflow, and
  `policies` on a task that logs in is an admission error instead of being
  dropped silently.
- One Vault cluster, and the client's namespace for login.
- A Consul login that fails for any reason but a refusal is retried with the
  allocation pending, rather than failing the allocation at once.
- When Consul refuses a service registration, the task gets an event.
- The Consul login request carries no Consul token.
- The Envoy bootstrap reads its token from a file, runs with an allowlisted
  environment, and saves neither the token nor `CONSUL_HTTP_AUTH`.
