# Workload Identity for Vault and OpenBao

## Context

Wander signs one Ed25519 identity token per task when a plan is applied. That
token has no audience or expiry, and no endpoint publishes the public keys, so
the JWT auth methods in Vault and OpenBao cannot verify it. This work brings
workload identity to parity with the reference binary in two pull requests,
each working end to end:

1. Identity tokens an outside verifier can check: named identities with an
   audience and TTL, renewal before expiry, a published key set, and OIDC
   discovery.
2. Vault login on top of those tokens: `vault { role }`, the server's
   `default_identity`, and the client login.

A cluster upgrades from Wander 0.1.x in place. A 0.1.x snapshot restores with
its keys, a leader publishes keys made before public keys were stored, and jobs
that use named identities wait until every server runs Wander 0.2.0 or later.
Clients are upgraded before such jobs are submitted.

The PRD, `prds/done/prd-workload-identity-vault.md`, records the owner
decisions of 2026-12-04 that this work follows, and
[the compatibility matrix](../compatibility/workload-identity.json) maps each
behavior to its evidence and tests.

## Compatibility target

Job syntax, job JSON, token placement, token claims, and the well-known
endpoints match the reference. Evidence follows the
[license-safe parity method](license-safe-parity-method.md): public
documentation and black-box observation of an official binary, never later
source code.

## Public documentation

Accessed 2026-12-01:

- https://developer.hashicorp.com/nomad/docs/job-specification/identity
- https://developer.hashicorp.com/nomad/docs/concepts/workload-identity
- https://developer.hashicorp.com/nomad/docs/job-specification/vault
- https://developer.hashicorp.com/nomad/docs/configuration/vault
- https://developer.hashicorp.com/nomad/docs/configuration/server

Documented behavior this work follows:

- `name` defaults to `default`, and only one block per task may omit it.
- `change_mode` is `noop`, `restart`, or `signal`, and `signal` needs
  `change_signal`.
- The client renews an identity at about half its TTL.
- The JWKS endpoint needs no token and supports blocking queries.
- Discovery is served only when `oidc_issuer` is set.
- A replacement root key is prepublished in the JWKS at half of
  `root_key_rotation_threshold`, and becomes active at the full threshold.

Accessed 2026-12-03, for the Vault login:

- https://developer.hashicorp.com/nomad/docs/job-specification/vault
- https://developer.hashicorp.com/nomad/docs/v1.8.x/job-specification/vault
- https://developer.hashicorp.com/nomad/docs/configuration/vault
- https://developer.hashicorp.com/nomad/docs/v1.8.x/configuration/vault
- https://developer.hashicorp.com/nomad/docs/v1.8.x/job-specification/identity
- https://developer.hashicorp.com/nomad/docs/secure/vault/acl
- https://developer.hashicorp.com/nomad/docs/v1.8.x/integrations/vault/acl

Documented behavior the Vault login follows:

- `vault.role` names the JWT auth role the task logs in with. When it is
  empty the client uses its own `create_from_role`, and after that the auth
  method's `default_role`.
- `vault.cluster` defaults to `default`.
- `allow_token_expiration` stops renewal. The client also stops renewing a
  token that cannot be renewed.
- `env`, `disable_file`, `change_mode` and `change_signal` keep their meaning.
  `policies` belongs to the token workflow only.
- Servers add `vault.default_identity` (`aud`, `env`, `file`, `ttl`) to every
  task that has a `vault` block and no identity named `vault_<cluster>`, under
  that name. An identity of that name in the job wins. A task that sets
  `policies` and no `role` gets none and keeps the token workflow.
- Clients log in at `vault.jwt_auth_backend_path`, which defaults to
  `jwt-nomad`.
- `create_from_role` is a server setting in the token workflow and a client
  setting for the login.
- When renewal fails, the client logs in again. If that works, it rewrites
  the token and applies `change_mode`.
- On the Vault side, the documented setup is a JWT auth method with
  `jwks_url` and `jwt_supported_algs` including `EdDSA`, and a role with
  `bound_audiences`, `user_claim`, `claim_mappings`, `token_period` and a
  service token type.

## Black-box evidence

- Baseline: the official `hashicorp/nomad:2.0.7` container image,
  `sha256:e3f31dad30ec4ae6ab2f3799cea40a87d12bb4be88bbb75234f63f4f90c6c52d`.
- Setup: a disposable `-dev` agent in a local container with no published
  ports, synthetic `raw_exec` jobs, and an issuer of
  `https://wander.example.invalid`.
- Captured: 2026-12-01.

### Job JSON

- An unnamed `identity` block goes to `Task.Identity`, and named blocks go to
  `Task.Identities`.
- Fields: `Name`, `Audience`, `ChangeMode`, `ChangeSignal`, `Env`, `File`,
  `Filepath`, `TTL` (nanoseconds), `ExtraClaims`, and `ServiceName`.
- The server always stores a default identity, even when the job has no
  unnamed block. It sets `Name` to `default` and `Audience` to
  `["nomadproject.io"]`, overwriting any audience the job sets. The CLI parser
  keeps the job's value; the server replaces it at registration.
- An unset `ChangeMode` is stored as `""`, not `"noop"`.
- A block with `name = "default"` is the default identity. The parser routes
  it to `Task.Identity` like an unnamed block, unless an unnamed block came
  first. In that case the server keeps the last default block, as it does
  for two unnamed blocks.
- `extra_claims` is an attribute holding a list of strings. A map value fails
  with `Unsuitable value: list of string required`, and block syntax fails
  with `Unsupported block type`.

### Token delivery

| Identity | Env var (`env = true`) | File (`file = true`) |
| --- | --- | --- |
| default | `NOMAD_TOKEN` | `secrets/nomad_token` |
| named | `NOMAD_TOKEN_<name>` | `secrets/nomad_<name>.jwt` |

- `filepath` replaces the file location, relative to the task directory. The
  token is not also written under `secrets/`.
- The env var holds the same token as the file.

### Token claims

- Header: `alg` is `RS256`, `kid` is the root key ID, and `typ` is `JWT`.
- `sub`: `<region>:<namespace>:<job>:<group>:<task>:<identity name>`, with
  `default` as the default identity's name.
- `aud`: the identity's audience. A single value serializes as a string.
- `exp`: `iat` plus the TTL on named identities. The default identity has no
  `exp`.
- `iss`: the configured `oidc_issuer`, on every token, only when it is set.
- `jti`: a new UUID per token.
- `iat` and `nbf`: the signing time.
- Retained claims: `nomad_namespace`, `nomad_job_id`, `nomad_allocation_id`,
  and `nomad_task`.

### Well-known endpoints

- `GET /.well-known/jwks.json`:
  - It ignores authentication, so a garbage token still gets a 200.
  - It returns `X-Nomad-Index`, `X-Nomad-Knownleader`, and
    `X-Nomad-Lastcontact`. A blocking query held for its full `wait`.
  - It sends `Cache-Control: max-age=<seconds>`. The value observed was about
    16 days; what it derives from was not determined.
  - A `POST` gets `405 Invalid method`.
- `GET /.well-known/openid-configuration`:
  - It returns `issuer`, `jwks_uri` (the issuer plus `/.well-known/jwks.json`),
    `id_token_signing_alg_values_supported: ["RS256","EdDSA"]`,
    `response_types_supported: ["code"]`, and
    `subject_types_supported: ["public"]`.
  - It sends no index or cache headers.
  - Without `oidc_issuer` it answers `404`, `text/plain`, with the body
    `OIDC Discovery endpoint disabled`.

### API authentication

| Token | Read the job's variable | `/v1/acl/token/self` | `/v1/jobs` |
| --- | --- | --- | --- |
| default identity | 200 | 404 `ACL token not found` | 403 |
| named identity | 200 | 404 `ACL token not found` | 403 |
| garbage or none | 403 | not tried | not tried |

The reference does not check the audience, so a named token authenticates
like the default one.

### Validation

| Spec | Result | Message |
| --- | --- | --- |
| `ttl` on the default identity | rejected | `ttl for default identity not yet supported` |
| name `a/b` | rejected | `invalid name "a/b". Must match regex ^[a-zA-Z0-9-_]{1,128}$` |
| `change_mode = "signal"`, no `change_signal` | rejected | `change_signal must be specified when using change_mode="signal"` |
| `change_mode = "bogus"` | rejected | `invalid change_mode: bogus` |
| labeled block | rejected | `Extraneous label for identity; No labels are expected for identity blocks.` |
| named, no `aud` or `ttl` | warning | `identities without an audience are insecure`, `identities without an expiration are insecure` |
| `env = true` with `change_mode = "signal"` | warning | `using env=true without change_mode="restart" may result in task not getting updated identity` |
| `change_mode = "restart"` on the default identity | accepted | |
| duplicate names | accepted | Both identities are kept. |
| two unnamed blocks | accepted | The last block replaces the first. |
| `filepath = "../../escape.jwt"` | accepted | |

Warnings print with an `Identity[<name>]` prefix.

### Vault login

- Baseline: the same `hashicorp/nomad:2.0.7` image as one server and client
  with a data directory, under a restart loop, beside
  `hashicorp/vault:2.2.2@sha256:dfa48c2fa2b0099ccb47681ec5c4804bf5aec9d6879ecfee07ad4b92a5427ad6`
  in dev mode with a file audit device, and
  `openbao/openbao:2.7.3@sha256:ba4b133eb9586630024e71a617e66f37f29cc3534cdd46a6233e098ceded8dc9`.
- Setup: JWT auth mounted at `jwt-nomad` with a default role (30-minute
  period), a role with a 20-second TTL and 60-second max, and a batch role,
  on an internal Docker network with no published ports and synthetic
  `raw_exec` jobs.
- Captured: 2026-12-03.

**Job JSON.**

- The CLI parser leaves `Role` and `Cluster` as `""` and `Namespace` and
  `AllowTokenExpiration` as `null` when they are unset. The server stores
  `Cluster: "default"`, `ChangeSignal: "SIGHUP"`, `Namespace: ""` and
  `AllowTokenExpiration: false`.
- `policies` still parses, and the server stores `Policies: null` without a
  warning.

**The added identity.**

- `default_identity` becomes `{Name: "vault_default", Audience, TTL, Env,
  File, ChangeMode: "", ExtraClaims: null}` in `Task.Identities`.
- A job's own `vault_default` (here with `aud = ["custom.example"]` and a
  two-minute `ttl`) is stored as written, and nothing is added.
- Every job given the identity with `env = true` gets the warning
  `Identity[vault_default] using env=true without change_mode="restart" may
  result in task not getting updated identity`.

**Delivery and claims.**

- The identity reaches the task as `NOMAD_TOKEN_vault_default` and
  `secrets/nomad_vault_default.jwt`.
- `secrets/vault_token` is mode `0644`, owned by root. The task environment
  has `VAULT_TOKEN` only: no `VAULT_ADDR`, and no `VAULT_NAMESPACE` when no
  namespace is set.
- The token carries the named-identity claims, plus `vault_role` only when
  the job sets `role`.

**Login and renewal.**

- The client writes `auth/jwt-nomad/login` with the keys `jwt` and `role`.
  `role` is sent as `""` when neither the job nor the client sets one, and
  Vault then uses `default_role`.
- Renew-self is called with `increment: 0` at about half the remaining TTL.
  Batch tokens and `allow_token_expiration` tokens are never renewed.
- At the token's max TTL, renewal fails with 403 and the task is killed with
  `Vault: failed to renew vault token`, with or without a template and with
  `change_mode = "noop"`.
- After an agent restart, a recovered service token is renewed, a recovered
  batch token is renewed, refused with 403 and its task killed, and a
  recovered `allow_token_expiration` token is left alone.
- At task stop the client sends Vault nothing, and the token stays valid until
  its TTL runs out.

**Errors.**

- A role that does not exist (400 `role "nope" could not be found`) or a wrong
  audience (400 `invalid audience (aud) claim`) fails the task hook, and the
  task is not restarted: `Error was unrecoverable`.
- `cluster = "other"` fails registration with 500: `Vault "other" not enabled
  but used in the job` and `Task t uses Vault cluster other but does not have
  an identity named vault_other and no default identity is provided in agent
  configuration`.
- A server with no `vault` block rejects every job with a `vault` block, even
  one that has its own `vault_default`: `Vault "default" not enabled but used
  in the job`.

**OpenBao.** It reports `version: "2.7.3"` with no prefix, so the client's
Vault fingerprint and the implied version constraint work as they are.

### Consul identities

- Baseline: the official Nomad 2.1.1 binary (revision
  `d0f21042997689c7690421ede8849be694e2ce46`, sha256
  `611293c617653b49e2fcd1b40f18e1946d713b806be6429628b8941cdad44665`) as one
  server and one client, beside
  `hashicorp/consul:2.1.1@sha256:a88c5e1c766c8060c70310127b045ab9073b97e7bbeb81da63906c8e23738e04`
  with ACLs on and deny by default.
- Setup: the JWT auth method `nomad-workloads` on the server's JWKS, a service
  binding rule and a task role binding rule, servers with `task_identity` and
  `service_identity` (`aud = ["consul.io"]`, `ttl = "1h"`), on an internal
  Docker network with no published ports and synthetic `raw_exec` jobs.
- Captured: 2026-12-15.

**Which groups have a `consul` block.**

- The CLI sends `"Consul": null` for a group without a block, and
  `{"Namespace": "", "Cluster": "", "Partition": ""}` for `consul {}`.
- The server stores `null` for a group without a block, and its tasks get no
  `consul_default`. Any group object, including `{"Namespace": ""}` sent as
  JSON, is stored with `Cluster: "default"`, and every task gets
  `consul_default`.
- A job-level `ConsulNamespace` without a group block is accepted, stored as
  `""`, and adds neither a block nor an identity.

**Service identity names.**

- A Consul service's `identity { name = "custom" }` is stored as
  `consul-service_<service>-<port label>`, with its own `aud` and `ttl` kept,
  and `ServiceName` set to the service name.
- Its login sends `requested_by: nomad_service_<service>`, and its `sub` ends
  in `:<service>:consul-service_<service>-<port label>`.
- The name is built from the service name as written. A group service
  `${NOMAD_META_svc}-grp` on port `http` is stored as
  `consul-service_${NOMAD_META_svc}-grp-http`, and task `t`'s service
  `${NOMAD_TASK_NAME}-web` without a port as
  `consul-service_t-${NOMAD_TASK_NAME}-web-`. `ServiceName` and the token's
  `sub` keep the raw text too. An 80-character task with a 61-character
  service gives a 158-character name. All three jobs are accepted.
- All three log in. The `nomad_service` claim and `requested_by` carry the
  interpolated name (`metaname-grp`, `t-web`), so the binding rule gives the
  token a service identity for the name the service registers under.
- The long name registers with its login token. Both interpolated services
  register with the client agent's token instead.

**Job updates.**

- Adding a Consul service and changing a service identity's `ttl` are both
  in-place updates. The plan shows the added service's identity.
- The allocation logs in no new service. The added service registers with the
  client agent's token, and the changed `ttl` is stored with no new login.

## Implementation boundary

Wander deliberately differs from the reference here:

- Tokens are signed with Ed25519 (`EdDSA`), and discovery advertises only
  `EdDSA`. Vault and OpenBao accept it unless an auth method pins
  `jwt_supported_algs` to `RS256`.
- `aud` is always a JSON array, even with one value. The reference writes a
  single audience as a string. Verifiers accept both forms, and matching it
  would need a process-wide switch in the JWT library.
- Only the alloc's current default token authenticates to Wander's API. A
  named token is meant for another service; accepting it would let that
  service replay it against Wander, whatever its `aud`. A default token signed
  before the upgrade, with no `aud` and no `exp`, keeps working while its
  allocation runs.
- Duplicate names, more than one default identity (unnamed or named
  `default`), a `filepath` that leaves the task directory, and a named
  identity without an `aud` are validation errors. The reference accepts the
  first three and only warns about the last.
- Three validation messages are Wander's own: `identity "<name>" is declared
  more than once`; an unknown `change_mode` that lists the allowed values,
  `invalid change_mode "<mode>": must be one of noop, restart, signal`; and
  `Service <name> has an identity with an empty name`, for an unnamed identity
  on a service Consul does not provide.
- `extra_claims` is not parsed yet, so a job using it fails with HCL's
  unsupported-argument error. It names claims defined on the namespace, which
  Wander does not support, and Vault does not need it. Namespace claims and
  the field come together in a follow-up.
- A Consul service whose name is interpolated at runtime, such as
  `${NOMAD_META_svc}-grp`, keeps its identity in the job, but the servers do
  not sign it and its allocation does not log in with it. Tokens are signed
  when the plan is applied, before the client knows the name, so a token would
  name the uninterpolated text. The reference logs such a service in and still
  registers it with the client agent's token; Wander uses that token without
  the login.
- The JWKS sends `Cache-Control: max-age=3600`. The reference sent about 16
  days, from a source that was not determined. One hour keeps a verifier's
  cached key set from outliving a deleted key by long.
- The allocation's `SigningKeyID` is now `SigningKeyIDs`, a list of every key
  that signed one of its tokens, because renewal can sign with a newer key
  than plan apply did.
- The leader signs every identity at plan apply and stores the tokens on the
  allocation. Renewed tokens are returned to the client and kept in its state
  database, never written to Raft; a renewal writes to Raft only to record a
  signing key the allocation does not list yet. A client that loses its state
  renews through the servers.
- A named identity's `ttl` must be at least one minute. Every renewal is a
  server RPC and a signature, so a shorter TTL across many allocations would
  load the servers.
- A key that no longer signs is deleted only when no running allocation lists
  it among its signing keys and the longest named-identity `ttl` has passed
  since it stopped signing. The first rule covers default tokens, which never
  expire; the second covers a named token replaced on renewal that is still
  valid.
- A manual rotation creates a new key and retires any prepublished one, which
  sat in the same keystore. Only the rotation core job promotes the
  prepublished key, and it creates a new key if the leader lacks that key's
  material.
- Deleting a root key that still encrypts variables, or that signed tokens a
  live allocation holds, needs `force`.
- `oidc_issuer` must be the same on every server, since each server signs with
  its own setting.
- The legacy Vault token workflow stays alongside the new login.

For the Vault login, Wander deliberately differs from the reference here:

- **Which flow a task uses.** A task logs in when, after admission, it has an
  identity named `vault_default`, either its own or one the servers added from
  `default_identity`. The servers add none to a task that sets `policies` and
  no `role`, so jobs written for the token workflow keep it while the servers
  have both a token and `default_identity`; the reference has no token
  workflow and moves every task to the login. Any other task with a `vault`
  block uses the token workflow, which needs `policies` and the servers' Vault
  token, whatever `allow_unauthenticated` says. A `role` on such a task is an
  admission error that points at `vault_default` and `default_identity`.
  `policies` on a task that logs in is an admission error; the reference drops
  it silently.
- **`allow_unauthenticated` covers the token workflow only.** A task that logs
  in needs no submitter Vault token; the role's `bound_claims` decide what it
  can read.
- **A failed renewal means a new login, not a kill.** The client logs in again
  with the task's current identity token, rewrites the token file, and applies
  `change_mode`. The reference kills the task.
- **Renewal that cannot start.** When Vault refuses to start renewing a new
  token, such as a 403 on renew-self, the client tells the task with an event
  and gets another token after a backoff. After five new tokens in a row, in
  either flow, it kills the task as failed.
- **A token that cannot be renewed is replaced before it expires.** A batch or
  non-renewable token with a lease gets a new login once 70 to 73 percent of
  its ttl has passed, as the Vault API's lifetime watcher decides, with
  `change_mode`, unless the task sets `allow_token_expiration`.
- **Restore checks the token.** A recovered token is looked up with
  lookup-self, then renewed only if it is renewable, has a lease, and the task
  does not set `allow_token_expiration`. A batch token is kept without
  renewal, and a token Vault refuses, or whose renewal cannot start, is
  replaced by a new login, which applies `change_mode` when the task is still
  running. A lookup that fails for any other reason, such as Vault being
  unreachable, is retried with backoff and the token kept. In the token
  workflow, a recovered token whose renewal cannot start is replaced by a newly
  derived one, with `change_mode` the same way. The reference renews a
  recovered batch token, gets 403, and kills the task.
- **Login failures.** A login Vault refuses with a 4xx other than 412 or 429
  kills the task as failed, as the reference does. Anything else, such as
  Vault being unreachable or rate limiting, or the client's Vault connection
  still starting, is retried with backoff. The client logs in only with an
  identity token that has more than 10 seconds left, so it cannot expire on
  the way to Vault; while the task waits for one, a task event says so.
- **One Vault cluster.** A `cluster` other than `default` is refused with the
  reference's two messages.
- **Namespace.** Login and renewal use the client's `vault.namespace`. A
  task's `vault.namespace` keeps its meaning for `VAULT_NAMESPACE` and
  templates.
- **Reloads.** A server reload applies the new `vault` block to admission as
  well as to the server's Vault client, so a removed `token` or a new
  `default_identity` takes effect for the next registration. Clients read
  `jwt_auth_backend_path` at startup, so changing it needs a client restart.
  Stored job versions keep the identity added when they were registered until
  they are registered again.
- `extra_claims` on `default_identity` is rejected with its own error, for the
  same reason as on job identities.
- A server with no Vault `token` starts without contacting Vault, and the
  token workflow's calls fail with `no Vault token configured`.
- `DeriveVaultToken` refuses a task that has a `vault_default` identity, so a
  node cannot get a server-derived token for a job that logs in.
- `secrets/vault_token` is written with mode `0644` and the private copy with
  `0600`. Earlier Wander releases wrote the secrets copy with `0666`.

## Threat model

**Token replay.** A task sends a named token to the service it names, so that
service, its logs, or anything in between could replay it.

- Wander's API accepts only the default token stored on the allocation,
  compared in constant time, so a named token never authenticates to Wander.
  A terminal allocation's token is refused.
- Named tokens expire after their `ttl`, one minute at least, and every token
  has its own `jti`, so a verifier can refuse a repeat.
- Tests: `TestServer_VerifyClaim_DefaultIdentityOnly`,
  `TestAllocation_ToWorkloadIdentityClaims_UniqueJTI`.

**Audience confusion.** A token meant for one verifier is accepted by another.

- Every named identity must set `aud`, and the default token carries
  `nomadproject.io`, so a verifier that binds its audience refuses tokens meant
  for anyone else. Wander's own API does not depend on `aud`, since it matches
  the exact token.
- A token's claims cannot be changed without breaking its signature.
- Tests: `TestTask_Validate_Identities`,
  `TestTask_Canonicalize_DefaultIdentity`,
  `TestEncrypter_VerifyClaim_TamperedAllocID`.

**Key rotation races.** A verifier meets a token signed with a key it does not
have, or a key disappears while tokens it signed are still in use.

- A replacement key is published about 15 days before it signs, half the
  default 30-day threshold, far longer than the JWKS's one-hour cache. A manual
  rotation skips that lead, and its command docs say so.
- A retired key stays until no running allocation holds a token it signed and
  the longest `ttl` has passed since it stopped signing. The time it stopped
  comes from the Raft log, so every server agrees on it.
- A prepublished key is never collected, and promotion falls back to a new
  key when the leader lacks the prepublished key's material.
- Deleting a key in use needs `force`, and a deleted key leaves every server's
  memory and disk.
- Tests: `TestCoreScheduler_RootKeyRotate_Prepublish`,
  `TestCoreScheduler_RootKeyGC_RotateAndRenew`,
  `TestCoreScheduler_RootKeyGC_HoldsForTTL`,
  `TestKeyringEndpoint_Delete_InUse`.

**Secrets in events, logs, files and state.**

- Errors, task events and logs from the identity hook, the renewal RPC and the
  keyring carry key IDs, allocation IDs and identity names, never a token or
  key material. The JWKS carries public keys only.
- Token files are replaced atomically through an `os.Root` on the task
  directory and owned by the task user, so a symlink the task plants cannot
  send the write anywhere else.
- Renewed tokens never enter Raft or its snapshots; the client keeps them in
  its state database.
- Tests: `TestHTTP_JWKS_NoPrivateKeyMaterial`,
  `TestIdentityHook_Prestart_SiblingTaskSymlink`,
  `TestIdentityHook_Renew_SavesTokens`.

**Vault tokens on the login path.**

- The login sends only the identity token and the role. The client clears
  its own Vault token first, so the agent environment's `VAULT_TOKEN` never
  travels with a login.
- Login errors in task events and logs carry the Vault status, URL and error
  text, never the identity token or a Vault token, because Vault's API errors
  do not include the request body.
- The private token copy is `0600`, the secrets copy cannot be written by
  group or others, and both are replaced atomically.
- A task that logs in cannot also get a token derived by the servers.
- A login Vault refuses is not retried, so a misconfigured role does not
  hammer Vault; only temporary failures back off and retry.
- Tests: `TestSecretTokenFile_Write`, `TestVaultHook_writeToken_Modes`,
  `TestVaultHook_writeToken_ReplacesAtomically`,
  `TestClientEndpoint_DeriveVaultToken_IdentityTask`,
  `TestVaultClient_LoginWithJWT_NoAgentToken`,
  `TestVaultClient_LoginWithJWT_Errors`, `TestVaultHook_Identity_LoginRefused`.

**Stale identity tokens.** A Vault token lives at most its role's max TTL,
and every new login uses the task's current identity token. The client never
sends an expired identity token; it waits, with a task event, until the
identity hook renews it.

- Tests: `TestVaultHook_Identity_RenewalFailure`,
  `TestVaultHook_Identity_WaitsForToken`, and `TestVaultLogin` in the
  integration suite.

## Work checklist

### Pull request 1: verifiable identity tokens

- [x] Bug fixes, each with a failing test first:
  - [x] `SignClaims` returned an empty token when a key arrived during retry.
  - [x] The node secret reached the task as `NOMAD_TOKEN`.
  - [x] The identity hook raced with alloc updates.
  - [x] Automatic key rotation never fired at the default threshold.
  - [x] Deleted keys survived in memory on followers and on disk.
  - [x] Vault `change_mode = "noop"` logged an error.
  - [x] `DeriveSIToken` continued after a validation error.
  - [x] A failed token RPC killed the task.
  - [x] Token files were rewritten in place.
  - [x] Signing panicked on an alloc whose task group was missing.
  - [x] The Vault token derive retried without waiting once its backoff
    overflowed, after about 16 failed attempts.
  - [x] When both the owned token write and its fallback failed, only the
    fallback error was reported.
- [x] Public keys in Raft, prepublished keys, `Keyring.ListPublic`, the JWKS
  and discovery endpoints, and `oidc_issuer`.
- [x] Match the observed headers: `Cache-Control` on the JWKS, with the
  one-hour value above, and no index headers on discovery.
- [x] Review fixes: token writes go through an `os.Root` on the task
  directory so a task's symlink cannot redirect them, not even into a sibling
  task; rotation counts a key's age from activation; manual rotation and
  in-use key deletion as above; the minimum `ttl` and a renewal request that
  names each identity once; new token directories that a non-root task can
  traverse; and renewal that stops on client shutdown.
- [x] PRD alignment: a 0.1.x snapshot restore that keeps keys and rebuilds
  key lists; public keys filled in for older keys; the version gate; the
  two-rule key retirement; the validation rules and messages above; renewed
  tokens kept by the client; and the compatibility matrix.
- [x] Job spec, API, and structs for named identities, with the validation
  above.
- [x] Claims and signing for named identities, with the default audience fixed
  to `nomadproject.io`, and every signing key recorded on the alloc.
- [x] The renewal RPC, which returns renewed tokens to the client and writes
  to Raft only to record a new signing key. The state store builds an alloc's
  key list from its tokens' `kid` headers and keeps the keys it already
  records through in-place updates and snapshot restores.
- [x] Client delivery and renewal: named token files and env vars, renewal at
  about half the remaining lifetime, and each identity's change mode. A token
  replaces the current one only if it expires later.
- [x] The API authentication rule: a workload token authenticates only if it
  is the default identity token its alloc holds.
- [x] An integration test where Vault verifies a task's identity before and
  after renewal, and a server serves discovery for its `oidc_issuer`.
- [x] Compatibility-boundary notes for the retained names.

### Pull request 2: Vault login

- [x] Bug fixes, each with a failing test first:
  - [x] `Vault.Copy` shared the `Policies` slice with the original.
  - [x] `DeriveVaultToken` wrote its results from several goroutines without a
    lock.
  - [x] When renewal of a freshly derived token could not start, the client
    derived again at once, in a tight loop.
  - [x] Setting the Vault token read the task without the task lock.
  - [x] `secrets/vault_token` was written with mode `0666`.
- [x] Job spec, API, and structs: `vault { role, cluster,
  allow_token_expiration }` in both parsers, with the server's defaults.
- [x] Agent configuration: `vault { default_identity, jwt_auth_backend_path }`,
  checked at startup, and servers that start without a Vault token.
- [x] Admission: `default_identity` added to tasks without `vault_default`,
  the flow rules and cluster check above, the `vault_role` claim, and
  `DeriveVaultToken` refusing tasks that log in.
- [x] Client: the task's current identity tokens handed to the Vault hook,
  `LoginWithJWT` and `LookupSelf`, login errors sorted into final and
  temporary, and the Vault hook's login, renewal, new login after a failed
  renewal, and restore.
- [x] Integration: an OpenBao dev server for client 3, and `TestVaultLogin`
  against Vault and OpenBao beside the token workflow's tests on one cluster.
- [x] The operations guide, compatibility-boundary names, and the integration
  README.

## Verification

- Each fix and feature has a test that fails before the change and passes
  after it.
- Package tests:
  `go test ./nomad/... ./client/... ./command/agent/... ./jobspec/... ./jobspec2/... ./scheduler/... -count=1`.
- The identity hook passes under `-race`.
- `make generate-structs` leaves no diff, and `make check`, the license
  boundary check, `govulncheck`, and Deslop pass.
- The integration test passes against Vault and OpenBao.
- The example jobs above parse in Wander with the same job JSON, except where
  the implementation boundary says otherwise.
