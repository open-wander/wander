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

The PRD, `prds/backlog/prd-workload-identity-vault.md`, records the owner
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
- Two validation messages are Wander's own: `identity "<name>" is declared
  more than once`, and an unknown `change_mode` that lists the allowed values,
  `invalid change_mode "<mode>": must be one of noop, restart, signal`.
- `extra_claims` is not parsed yet, so a job using it fails with HCL's
  unsupported-argument error. It names claims defined on the namespace, which
  Wander does not support, and Vault does not need it. Namespace claims and
  the field come together in a follow-up.
- `ServiceName` is not implemented. Service identities belong to the Consul
  integration, which is out of scope.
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

- [ ] `vault { role, cluster, allow_token_expiration }`, the server's
  `default_identity`, and the client login.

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
