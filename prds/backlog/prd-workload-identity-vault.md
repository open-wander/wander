# PRD: Vault and OpenBao integration through workload identity

Source: issue #126 (proposal by a maintainer). Owner decisions recorded
2026-12-01 are marked **Decision**.

**Decision:** this ships in Wander 0.3.0, beside the migration features of
the 1.0 plan (`prds/backlog/prd-wander-1.0.md`).

## 1. Introduction

Today a Wander task gets a Vault token through the legacy workflow inherited
from Nomad 1.6.5. Each server holds a Vault token that can create child
tokens, and a job lists `vault { policies = [...] }`. The servers mint a token
with those policies for every task. This has three problems:

- The servers hold a long-lived, highly privileged Vault token.
- There are no per-job Vault roles, so policies cannot use claims such as the
  job or namespace.
- Vault and OpenBao cannot verify who is asking. They trust whatever the
  servers request.

Workload identity solves this. Wander signs a short-lived token (a JWT) for
each task that asks for one. Vault or OpenBao verifies that token against
Wander's public signing keys through a JWT auth method. The client logs in
with the token and the job's Vault role and gives the resulting Vault token to
the task. The servers hold no Vault token.

Wander already has the start of this from 1.6.5:

- `identity { env, file }` on a task
- an identity token signed with Ed25519 keys derived from the keyring
- the claims `nomad_namespace`, `nomad_job_id`, `nomad_allocation_id` and
  `nomad_task`

It has no audience, expiry, named identities, key rotation for identity
tokens, public key endpoints or Vault login.

## 2. Goals

- A task can get a Vault or OpenBao token with no Vault token on any server.
- Each job can use its own Vault role and claim-based policies.
- Standard JWT verifiers can check Wander's identity tokens: Vault, OpenBao and
  any OIDC-aware verifier that reads `/.well-known/jwks.json`.
- Jobs and clusters moved from Nomad 1.6.5 keep working unchanged.
  **Decision:** the legacy token workflow stays. It gets a deprecation notice
  but no removal date in this PRD.
- Keys rotate with no outage. A key is published before it signs, and stays
  published while any running allocation or unexpired named token may still
  use it.

## 3. Clean-room boundary

Workload identity for Vault appeared in Nomad after 1.6.5. Wander builds it
clean-room under `docs/plans/license-safe-parity-method.md`:

- Interface evidence comes only from public documentation, and from the
  proposal in issue #126, which describes the interface in its own words.
- Nobody working on this reads, fetches or uses source, tests, patches,
  changelogs or advisories from Nomad releases after 1.6.5, or from Nomad
  Enterprise. That includes the later `api` package and Terraform provider
  source.
- Vault and OpenBao are used as black boxes through their public APIs and
  documentation.
- A compatibility matrix (`docs/compatibility/workload-identity.json`) maps
  every public behaviour to a documentation URL, a black-box observation or a
  Wander requirement, in the style of the dynamic host volume contract.
- Tests use synthetic data only.

## 4. User stories

### US-001: Named and default identity blocks
**Description:** As a job author, I want to declare identities on a task so
that the task gets tokens for the audiences it needs.

**Acceptance Criteria:**
- [ ] **Decision (owner, 2026-12-04):** an identity is named with a `name`
  attribute, not a block label, matching the public job specification. A
  block label on `identity` fails to parse.
- [ ] A task with `identity { env = true }` and no `name` gets the default
  identity, as in 1.6.5. A job file valid on 1.6.5 parses and runs unchanged.
- [ ] A task with `identity { name = "vault_default" aud = ["vault.io"]
  ttl = "1h" file = true }` writes `secrets/nomad_vault_default.jwt` with
  `aud` `["vault.io"]` and `exp` one hour after `iat`.
- [ ] Two identity blocks with the same name on one task fail job validation
  with `identity "<name>" is declared more than once`.
- [ ] `change_mode` accepts `noop`, `restart` and `signal`. `signal` without
  `change_signal` fails validation, and any other value fails validation with
  the allowed list.
- [ ] `ttl` below 1m or a missing `aud` on a named identity fails validation
  with a fixed error naming the field.

### US-002: Standard claims
**Description:** As a Vault operator, I want standard JWT claims so that my
auth method can bind roles to them.

**Acceptance Criteria:**
- [ ] Every identity token carries `iss`, `sub`, `aud`, `iat`, `nbf`, `exp`
  and `jti`, plus the existing `nomad_namespace`, `nomad_job_id`,
  `nomad_allocation_id` and `nomad_task`, which keep their names and values.
- [ ] `sub` is `<region>:<namespace>:<job>:<group>:<task>:<identity name>`.
  A test pins the format.
- [ ] `jti` is unique per signed token across 10,000 signings.
- [ ] `iss` equals the server's `oidc_issuer` when set and is omitted when
  unset, so 1.6.5 verifiers that do not check `iss` still accept the token.
- [ ] A token signed for one allocation fails verification when presented
  with another allocation's ID in the claims (tamper test).

### US-003: Expiring identities and renewal
**Description:** As an operator, I want identities to expire and be renewed so
that a leaked token is useful for a bounded time.

**Acceptance Criteria:**
- [ ] **Decision (owner, 2026-12-04):** the leader signs every identity of
  an allocation, default and named, when it applies the plan, and stores the
  tokens on the allocation, as 1.6.5 does for the default identity. The HTTP
  API never returns them. A task starts with no extra call to the servers, and
  a restarted client finds its first tokens on the allocation.
- [ ] The client renews a named identity through a new RPC that the server
  authorises against the allocation's node. Renewed tokens are kept in the
  client's state database and are not written to Raft. A renewal writes to
  Raft only when the new token is signed with a key the allocation does not
  yet record, to add that key ID.
- [ ] The client renews an identity once more than half its TTL has passed.
  A test with a 2m TTL sees a new token, with a later `exp`, before the first
  one expires.
- [ ] On renewal, the file and environment are updated and `change_mode` is
  applied: `noop` changes nothing else, `restart` restarts the task once, and
  `signal` sends `change_signal` once.
- [ ] If the servers cannot be reached, the client keeps the current token
  until it expires and retries with backoff. The task is not killed because
  renewal failed.
- [ ] The default identity with no `ttl` behaves as in 1.6.5, with no `exp`
  and no renewal.

### US-004: Ed25519 signing keys and rotation
**Description:** As an operator, I want identity tokens signed with the
keyring's Ed25519 keys and rotated safely so that Vault and OpenBao can
verify them across a key rotation.

**Acceptance Criteria:**
- [ ] **Decision (owner, 2026-12-04):** identity tokens are signed with
  Ed25519 (JWS `alg` `EdDSA`), as in 1.6.5. Wander adds no RSA keys. Vault
  and OpenBao both accept EdDSA tokens through the JWT auth method.
  Verifiers that accept only RS256 or ES256 cannot verify these tokens;
  support for them is out of scope.
- [ ] A rotated key is published in the JWKS at least one renewal interval
  before it becomes the signing key.
- [ ] **Decision (owner, 2026-12-04):** a key that no longer signs is
  deleted from the keyring and the JWKS only when both hold:
  - no running allocation records it among the keys that signed its tokens
    (`SigningKeyID` in 1.6.5, extended to every key used). This protects
    default identities, which have no `exp`, so no timer can cover them.
  - the longest named-identity TTL in use has passed since the key stopped
    signing. This protects a named token that was replaced on renewal by one
    signed with the new key but has not yet expired.
- [ ] A test rotates the key, renews a named identity, and checks that the
  old key stays in the JWKS until the TTL has passed, and stays while a
  running allocation still holds a default token signed with it.
- [ ] Each token's `kid` header names its key, and the JWKS lists that key
  as `kty: OKP`, `crv: Ed25519`, with the matching `kid`, `alg: EdDSA` and
  `use: sig`.
- [ ] A keyring snapshot from 0.1.x restores on this version with its Ed25519
  keys intact. A test restores a synthetic 0.1.x snapshot.

### US-005: Public key and discovery endpoints
**Description:** As a Vault operator, I want standard endpoints so that the
JWT auth method can find Wander's keys.

**Acceptance Criteria:**
- [ ] `GET /.well-known/jwks.json` returns the public keys as a JWK set, with
  no ACL token required, and `Cache-Control: max-age` no longer than the
  rotation lead time.
- [ ] `GET /.well-known/openid-configuration` returns `issuer` (the
  `oidc_issuer`), `jwks_uri`, `id_token_signing_alg_values_supported` and
  `response_types_supported`. It returns 404 when `oidc_issuer` is unset.
- [ ] Both endpoints are served on the HTTP listener of every server and
  forwarded by clients.
- [ ] Neither endpoint ever returns private key material. A test checks the
  JSON for the private parameter `d`.

### US-006: Vault and OpenBao login on the client
**Description:** As a job author, I want my task to receive a Vault token for
its role so that it can read secrets with no server-held token.

**Acceptance Criteria:**
- [ ] A task with `vault { role = "app" }` and a `vault_default` identity
  logs in at `<address>/v1/auth/<jwt_auth_backend_path>/login` with that role
  and the identity token. It writes the Vault token to
  `secrets/vault_token`, and to `VAULT_TOKEN` when `env` is true.
- [ ] Templates in the task render secrets with that token.
- [ ] The client renews the Vault token. When it cannot renew, it logs in
  again with a fresh identity and applies `vault { change_mode }`.
- [ ] A login failure keeps the task pending with an event that gives the
  Vault status code and the auth path, and no token or JWT text.
- [ ] The same tests pass against Vault and against OpenBao, both run as
  dev servers in the integration suite.
- [ ] A job using legacy `vault { policies = [...] }` on a server configured
  with a token behaves exactly as in 1.6.5. The existing Vault integration
  tests pass unchanged.

### US-007: Server Vault configuration
**Description:** As an operator, I want to configure workload-identity Vault
without a server token.

**Acceptance Criteria:**
- [ ] `vault { enabled, address, ca_file, namespace, jwt_auth_backend_path,
  default_identity { aud, ttl } }` parses. `jwt_auth_backend_path` defaults
  to `jwt-nomad`.
- [ ] With `default_identity` set and no `token`, servers start and never
  contact Vault.
- [ ] A job whose task has `vault {}` and no Vault identity gets the
  `default_identity` added at job submission. The added identity shows in
  `job inspect`.
- [ ] Setting both `token` and `default_identity` is allowed during
  migration. Each job uses the workload-identity path when it has a role, or a
  Vault identity, and the legacy path otherwise. A test covers both kinds of
  job on one cluster.

### US-008: Audience binding on the Wander API
**Description:** As a security reviewer, I want identity tokens for Vault to
be useless against Wander itself.

**Acceptance Criteria:**
- [ ] **Decision (owner, 2026-12-04):** the Wander API accepts a workload
  identity only when it is the default identity token stored on its
  allocation. Every named identity is refused with 403, whatever its `aud`,
  so a token sent to Vault or any other service cannot be replayed against
  Wander. A named token with `aud ["vault.io", "nomadproject.io"]` sent to
  `/v1/variables` is refused with 403.
- [ ] Newly signed default identities carry `aud ["nomadproject.io"]`. The
  value is recorded in this PRD's compatibility matrix from public
  documentation before implementation.
- [ ] A default token signed before the upgrade, with no `aud` and no `exp`,
  keeps working for Task API and variables access while its allocation runs.
  A test restores such an allocation from a synthetic 0.1.x snapshot and
  reads a variable with its token.

### US-009: Documentation and migration
**Description:** As an operator moving from the legacy workflow, I want a
documented path.

**Acceptance Criteria:**
- [ ] An operations guide shows how to configure the JWT auth method in Vault
  and in OpenBao against `/.well-known/jwks.json`, with a role that binds
  `nomad_namespace` and `nomad_job_id`.
- [ ] The guide shows how to move one job at a time from `policies` to
  `role`, with both paths active.
- [ ] The release notes state the deprecation of the legacy token workflow
  without a removal date.

## 5. Functional requirements

- FR-1: An identity block may set `name`. A block without `name` is the
  default identity. Fields: `aud`, `ttl`, `env`, `file`, `change_mode`,
  `change_signal`.
- FR-2: Tokens carry the standard registered claims, plus the existing
  Wander claims unchanged.
- FR-3: The leader signs every identity when it applies the plan and stores
  the tokens on the allocation. Identities with a TTL are renewed by the
  client through a server RPC; renewed tokens are not written to Raft.
- FR-4: Identity tokens are signed with the keyring's Ed25519 keys
  (`EdDSA`). Wander adds no other signing algorithm.
- FR-5: Keys are published before use. A key that no longer signs is
  deleted only when no running allocation holds a token it signed and the
  longest named-identity TTL has passed since it stopped signing.
- FR-6: `/.well-known/jwks.json` and `/.well-known/openid-configuration`
  are served without a token.
- FR-7: The client logs in to Vault or OpenBao through the JWT auth method,
  writes and renews the token, and applies `change_mode`.
- FR-8: The server `vault` block accepts `default_identity` and
  `jwt_auth_backend_path`, and needs no token for the workload-identity path.
- FR-9: The legacy token workflow is unchanged and remains supported.
- FR-10: The Wander API accepts only the default identity token stored on
  its allocation and refuses every named identity. New default identities
  carry `aud ["nomadproject.io"]`; default tokens signed before the upgrade,
  with no audience, keep working.
- FR-11: Errors, events and logs never contain a JWT, a Vault token or key
  material.

## 6. Non-goals

- Consul login through workload identity (separate PRD).
- The `secret` block (separate PRD).
- More than one Vault cluster per Wander cluster (separate PRD).
- Removing the legacy token workflow.
- Wander acting as a full OIDC provider. There is no authorization endpoint
  and no user login.
- Hardware security modules or external KMS for signing keys.
- RSA or ECDSA signing keys, and verifiers that accept only RS256 or ES256.

## 7. Technical considerations

- **Keyring:** keys are derived from root keys today, and identity tokens
  keep using those Ed25519 keys, so the keyring format does not change. Any
  new keyring metadata, such as the time a key was first published, needs
  the same minimum-version gate pattern as dynamic host volumes.
- **Mixed versions:** the new sign RPC and named identities need every server
  on the new version. Jobs that use them are refused with a fixed error until
  then.
- **Clients:** the Vault hook in the task runner exists for the legacy flow.
  The new login path sits beside it, chosen per task.
- **Determinism:** signing happens in RPC handlers or in the leader's plan
  applier before the Raft write, never in the FSM apply.
- **Security review:** this is security-sensitive. Before merge it needs:
  - `norman secure`
  - a threat model covering token replay, audience confusion, key rotation
    races and secrets leaking into events
- **Testing:** the integration suite gains an OpenBao dev server beside
  Vault. The JWKS is checked with an independent JWT library in tests, not
  only Wander's own verifier.

## 8. Success metrics

- On a cluster where no server holds a Vault token, a job with
  `vault { role }` renders a Vault secret through a template. This passes in
  CI on amd64 and arm64, against both Vault and OpenBao.
- The existing 1.6.5 Vault integration tests pass unchanged with the legacy
  token configured.
- A key rotation during a running job causes no failed renewals in the
  integration suite.
- The compatibility matrix has every row resolved with a cited test.

## 9. Open questions

1. Should `oidc_issuer` default to the server's advertised HTTP address, or
   stay unset?
2. Should the legacy path log a deprecation warning at server start when a
   Vault `token` is configured?
3. Does the Task API need a way to fetch a named identity on demand, or are
   file and env enough for this release?
