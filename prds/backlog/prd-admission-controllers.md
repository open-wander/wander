# PRD: External admission controllers for jobs

Source: issue #192 (proposal by the NACP maintainer), with requirements from
the comments on that issue. Decisions taken in this PRD are marked
**Decision**.

## 1. Introduction

Every job write in Wander passes through an admission chain on the server
that handles the RPC (`nomad/job_endpoint_hooks.go`). Mutators run first,
then validators. The chain is fixed in `NewJobEndpoints`
(`nomad/job_endpoint.go`):

- mutators: `jobCanonicalizer`, `jobImplicitIdentitiesHook`,
  `jobConnectHook`, `jobExposeCheckHook`, `jobImpliedConstraints`,
  `jobNodePoolMutatingHook`
- validators: `jobConnectHook`, `jobExposeCheckHook`, `jobVaultHook`,
  `jobNamespaceConstraintCheckHook`, `jobNodePoolValidatingHook`,
  `jobWorkloadIdentityVersionHook`, `jobValidate`,
  `memoryOversubscriptionValidate`

Operators cannot add to it. Teams that need organisation rules today put a
reverse proxy in front of the HTTP API. NACP (Nomad Admission Control Proxy)
is one such proxy: it decodes job submissions, runs OPA policies, webhooks
and image signature checks, and rewrites the request. A proxy has four
problems:

- It is bypassed by anything that reaches a server directly, including the
  local socket and server-to-server forwarding.
- It sees only the HTTP routes it knows. `Job.Revert`, `Job.Scale` and
  `Job.Dispatch` slip past it.
- It needs an extra token lookup per request to learn who is submitting.
- It must re-parse and re-serialise request bodies and patch warnings into
  responses.

This PRD opens the chain to external controllers. Wander gains a stable,
versioned extension point. It does not gain a policy engine: OPA, CEL or
custom code stay in the controller.

`Job.Register` (and `Job.Revert`, which calls it), `Job.Plan` and
`Job.Validate` run the chain today. `Job.Scale` and `Job.Dispatch` do not.
Validators check the job the mutators returned since #199.

## 2. Goals

- Operators can add mutating and validating controllers to the job
  admission chain through the server agent configuration.
- Controllers cannot be bypassed: every caller request that creates or
  changes a job version runs them, including `Job.Scale` and
  `Job.Dispatch`. Server-internal writes with no caller (periodic launches,
  deployment auto-revert) are excluded on purpose (US-005).
- A controller that is not who it claims to be, or has been swapped on disk,
  is detected before it sees a job.
- Built-in mutators keep their guarantees. A controller cannot undo them,
  and what a controller adds still gets implied constraints, Connect
  sidecars and defaults.
- Every change a controller makes is attributable after the fact, without
  writing job values into logs or events.
- **Decision:** nothing changes when no controller is configured.

## 3. Clean-room boundary

Admission control is an internal Nomad 1.6.5 mechanism that this PRD extends.
The design is Wander's own, under `docs/plans/license-safe-parity-method.md`:

- Evidence comes from current Wander source, the proposal and comments in
  issue #192, and NACP's own design and public documentation.
- General prior art comes from public documentation of other projects:
  Kubernetes admission webhooks and admission policies, the Envoy external
  authorization filter, and the public advisory for CVE-2024-41110 (Docker
  authorization plugins).
- Nobody working on this reads, fetches or uses source, tests, patches,
  changelogs or documentation from Nomad releases after 1.6.5, or from Nomad
  Enterprise. The design does not follow any later Nomad or Enterprise
  policy feature.
- Provenance of the author: NACP's admission chain was adapted from MPL-2.0
  Nomad before the BUSL-1.1 relicensing, and the author does not recall
  reading later Nomad changes to it. NACP formerly linked the Nomad main
  module for TLS test setup and one warning formatter. That dependency was
  removed; the formatter now comes from MPL-2.0 Nomad v1.6.3. No NACP code is
  proposed for Wander.
- This PRD was drafted with an AI assistant that was given Wander source,
  NACP source and the issue thread, and no later Nomad source.
- NACP is a separate project and consumes the protocol module from this PRD.
  Tests in Wander use a synthetic test controller, not NACP.

## 4. User stories

Phase 1 delivers plugin binary controllers and the whole admission pipeline.
Phase 2 adds remote controllers on the same protocol. US-014 builds on the
US-008 record and can ship after the rest of phase 1.

**Decision:** one protocol, two transports. Plugin binaries come first
because they need no certificates or network setup and reuse the go-plugin
support Wander has for task drivers and device plugins. HTTP is not offered.

### Phase 1: plugin binaries

### US-001: Controller configuration
**Description:** As an operator, I want to declare admission controllers in
the server configuration so that every server enforces the same rules.

**Acceptance Criteria:**
- [ ] Controllers are configured only in the server agent configuration. No
  API call adds, changes or removes a controller.
- [ ] The configuration is an ordered list:
  ```hcl
  server {
    admission {
      plugin_dir = "/opt/wander/admission"

      controller "nacp" {
        plugin          = "nacp"
        sha256          = "c47d...18f2"
        timeout         = "2s"
        failure_policy  = "fail"
        skip_namespaces = ["ops"]
        env             = { NACP_CONFIG = "/etc/nacp/nacp.hcl" }
      }
    }
  }
  ```
- [ ] There is no `type` key. What a controller does comes from its role
  report (US-003).
- [ ] The block is shaped so phase 2 adds `address` and `tls` as an
  alternative to `plugin` and `sha256`. A controller with both, or neither,
  fails validation.
- [ ] Unknown keys, duplicate names, a missing `sha256`, a `plugin` outside
  `plugin_dir`, and an unknown `failure_policy` fail validation with a fixed
  error naming the controller.
- [ ] `timeout` defaults to 2s and must be greater than zero.
- [ ] With several `-config` files, controllers are appended in file order.
  A name that appears in two files fails validation.
- [ ] A binary whose SHA-256 does not match `sha256`, a failed permission
  check, or a controller with no protocol version in common with the
  server fails agent startup, and fails a reload, which keeps the previous
  controllers. These are configuration errors, not runtime failures, so
  `failure_policy` does not apply to them.
- [ ] The configuration reloads on SIGHUP. A reload that fails validation
  keeps the previous controllers and logs the error.
- [ ] The admission configuration is validated in full before the reload
  changes anything else (TLS, Vault, workers), so an admission error never
  leaves a reload half applied.
- [ ] A reload restarts only controllers whose binary, `sha256`, `user` or
  `env` changed, so a SIGHUP for TLS or Vault does not disturb admission.
  A change to only `skip_namespaces`, `timeout`, `failure_policy` or
  `max_message_size` applies in place without a restart, which keeps the
  recovery runbook (US-009) non-disruptive. A replaced plugin finishes its
  calls in flight before it is stopped.
- [ ] The agent refuses to start, and a reload is rejected, if a plugin
  binary, `plugin_dir`, or any directory above `plugin_dir` up to `/` is
  writable by group or others, or is owned by anyone other than root or the
  agent's user (like OpenSSH's `StrictModes`). Otherwise an attacker who can
  write to `/opt` could replace `/opt/wander/admission` as a whole.
- [ ] **Decision:** a world-writable directory on that walk is accepted if
  it has the sticky bit (as `/tmp` does) and the entry below it is owned
  by root or the agent's user. The sticky bit stops other users from
  renaming or replacing that entry, so this is as safe as a directory they
  cannot write. Tests using `t.TempDir()` therefore pass without a dev-mode
  switch, and production enforcement is not weakened.
- [ ] Symlinks on the walk are resolved (for example `/var` to
  `/private/var` on macOS, `/var/run` to `/run`). Every directory on both
  the configured and the resolved path is checked; the symlink itself is
  not judged by its own mode. A symlink inside `plugin_dir` that leaves it
  is refused (US-002).
- [ ] Each plugin's checksum is logged at start and on every reload.

### US-002: Plugin binary controllers
**Description:** As an operator, I want to run a controller as a local
plugin binary so that I do not need a separate service or certificates.

**Acceptance Criteria:**
- [ ] Plugins load only from `plugin_dir`. A symlink that leaves `plugin_dir`
  is refused.
- [ ] The binary's SHA-256 is compared with `sha256` before every start and
  every restart.
- [ ] **Decision:** the file that is hashed is the file that runs, with one
  scheme on every platform. The server opens the binary once, copies the
  open file into a runtime directory owned by the agent's user and not
  writable by anyone else (mode 0755, the copy 0555), hashes the copy, and
  executes the copy. Hashing a path and then executing the path is not
  allowed, because the file could be swapped in between. The copy can be
  executed by a plugin running as another `user`, but nobody except the
  agent can change it. (Executing `/proc/self/fd/<n>` was rejected: after
  the switch to another `user` that path is no longer accessible.)
- [ ] The runtime directory must not be on a `noexec` mount. Startup fails
  with a fixed error if executing from it is not possible.
- [ ] After a crash, the supervisor re-hashes the binary before each
  restart. A mismatch at that point (the file was changed after startup)
  keeps the plugin stopped; calls follow its failure policy and the
  mismatch is logged with both values.
- [ ] A plugin starts with an empty environment plus the handshake value
  and the entries in `env`. The server's environment, including
  `VAULT_TOKEN`, never reaches it.
- [ ] Optional `user` runs the plugin as another user. Startup fails with a
  fixed error if the server cannot switch to it.
- [ ] A plugin never runs as root. Startup and reload fail with a fixed
  error if it would, either through `user` or because `user` is unset and
  the agent runs as root. The operations guide recommends a dedicated
  unprivileged user, because the agent's own user can read the keyring,
  the Raft data and the TLS keys in the data directory.
- [ ] The handshake uses a Wander-owned cookie for admission plugins,
  separate from the inherited driver plugin handshake.
- [ ] A plugin that does not complete its handshake within
  `startup_timeout` (default 10s) is stopped and counts as down.
- [ ] A crashed plugin is restarted with exponential backoff. Calls while it
  is down follow its failure policy (US-009).
- [ ] Every server starts its plugins, not only the leader, so a leader
  change does not pay start-up cost.
- [ ] The server calls a plugin concurrently. The protocol documentation
  states that controllers must handle concurrent calls.
- [ ] Plugin stderr is forwarded to the server log under the controller's
  name, with each line capped in length and the rate limited per
  controller, so a plugin cannot flood the server log or forge its lines.

### US-003: Protocol `wander.admission.v1`
**Description:** As a controller author, I want a small, versioned protocol
so that one implementation works as a plugin and as a remote service.

**Acceptance Criteria:**
- [ ] The protocol is a plain gRPC service. Role discovery, `Mutate` and
  `Validate` are ordinary RPCs. It uses no go-plugin handshake data and no
  go-plugin broker callbacks, so phase 2 serves it unchanged.
- [ ] At start, the server calls `Describe`. The controller reports its name,
  version, supported protocol versions and a list of roles (`mutate`,
  `validate`). An unknown role is ignored with a warning, so later roles and
  object kinds need no change to how controllers start.
- [ ] The report may also list the operations a controller wants
  (`register`, `revert`, `plan`, `validate`, `scale`, `dispatch`). An empty
  list means all. The server does not call a controller for an operation it left out,
  so a controller that has no rules about counts never adds latency to
  `job scale` or the autoscaler.
- [ ] A controller with no supported protocol version in common with the
  server is a configuration error (US-001). In phase 2, `Describe` is
  called on every connect and reconnect, and a remote controller counts as
  down, following its failure policy, until `Describe` succeeds with a
  compatible version.
- [ ] `Mutate` and `Validate` receive an `AdmissionRequest`: request ID,
  object kind (`job`), operation, the job as Wander `api.Job` JSON, the
  existing version as `api.Job` JSON (empty on create), and the request
  context (US-006).
- [ ] Scale and dispatch requests carry dedicated fields, not something the
  controller has to work out by comparing jobs: `scale` holds the previous
  and new count per changed group plus the scaling message, the `error`
  flag and the meta (arbitrary JSON values, `map[string]any`, so the proto
  carries it as JSON bytes, unlike the string map of dispatch meta);
  `dispatch` holds the parent job ID, the dispatch meta and the payload
  size. The payload itself is never sent.
- [ ] `max_message_size` per controller bounds requests and responses. Its
  default fits a job and its existing version above gRPC's 4 MiB default.
- [ ] `Mutate` returns an RFC 6902 JSON patch against the job it received,
  and warnings. An empty patch means no change.
- [ ] `Validate` returns violations and warnings. Each violation carries a
  stable `code` and a human-readable `message`.
- [ ] Each call has its own timeout. A controller with both roles keeps no
  state between its `Mutate` and `Validate` calls; the job it validates
  already contains its own changes.
- [ ] The `.proto` file and generated Go code ship as a separate Go module
  in this repository, so a controller can import the protocol without the
  Wander server module.
- [ ] A conformance test kit in that module checks a controller for
  concurrent calls, empty patches on a second run over its own output, and
  tolerance of unknown fields in the job.

### US-004: Pipeline order
**Description:** As an operator, I want a fixed, documented order so that
controllers cannot undo each other's checks or the built-in mutators.

**Acceptance Criteria:**
- [ ] `Job.Register` (and `Job.Revert` through it), `Job.Plan` and
  `Job.Validate` run, in this order:
  1. `jobCanonicalizer`
  2. the request checks that depend on no job content: the coarse ACL
     check (`submit-job` for Register and Plan, `read-job` for Validate),
     the `sentinel-override` check when `PolicyOverride` is set, and
     `registrationsAreAllowed` (load shedding), so neither an unauthorised
     request nor shed traffic reaches a controller
  3. on Register with `PreserveCounts`, the existing group counts are
     applied, so controllers see the count that will run
  4. external mutators, in configured order
  5. `jobCanonicalizer` again
  6. the remaining built-in mutators, in their existing order:
     `jobImplicitIdentitiesHook`, `jobConnectHook`, `jobExposeCheckHook`,
     `jobImpliedConstraints`, `jobNodePoolMutatingHook`
  7. the built-in validators on the final job: `jobConnectHook`,
     `jobExposeCheckHook`, `jobVaultHook`, `jobNamespaceConstraintCheckHook`,
     `jobNodePoolValidatingHook`, `jobWorkloadIdentityVersionHook`,
     `jobValidate` and `memoryOversubscriptionValidate`
  8. the external validators on the final job, only if step 7 found no
     violations, so controllers never receive a structurally invalid job
- [ ] **Decision:** `PreserveCounts` moves from after admission to step 3.
  Today it overwrites counts after the validators ran, so a count rule
  would see the submitted count (say `1`) while the job keeps `50`, and a
  mutator's change to a count would be silently overwritten while the
  audit record claims it applied. Side effect, accepted by the
  maintainers: built-in validation then checks the preserved counts
  against `scaling.min/max`, so a resubmission with `PreserveCounts` whose
  new limits exclude the running count is refused. The upgrade guide says
  so.
- [ ] **Decision:** mutate and validate are never interleaved per
  controller, and there is no setting to choose a strategy. Per-controller
  interleaving would let a later controller undo an earlier check, and no
  controller would validate what the built-in mutators add.
- [ ] Configured order is meaningful. One mutator may read what an earlier
  one set, and the last writer of a field wins.
- [ ] A controller that adds a `vault` block, a service or a task group gets
  the same implied constraints, Connect sidecars and defaults as if the
  submitter had written it. In particular, a `vault` block on the default
  cluster added by a controller gets the servers' `vault_default` identity
  from `jobImplicitIdentitiesHook`, and a named identity added by a
  controller is refused by `jobWorkloadIdentityVersionHook` while a server
  in the region is too old to sign it.
- [ ] A built-in hook added to `NewJobEndpoints` later joins step 6 (a
  mutator) or step 7 (a validator) without a change to this pipeline.
- [ ] Within step 7 and within step 8, every validator runs even after one
  rejects the job, and all violations are returned together, as
  `admissionValidators` does today.
- [ ] A job cannot opt out of a controller. A controller that cares about
  some jobs only returns an empty patch and no violations for the others.
- [ ] Checks that depend on job content (volume mounts, CSI plugins) stay
  after admission, so they see what controllers added.
- [ ] **Decision:** `Register` reads the existing job again after admission,
  as it does today. If `PreserveCounts` was used and the existing job's
  `JobModifyIndex` changed since step 3 (for example a `job scale` ran
  while controllers were working), the request fails with a retryable
  conflict instead of writing old counts over the new ones. Without
  `PreserveCounts` nothing changes: the last writer wins, as today.
- [ ] `Job.Plan` also runs `validateJobUpdate` against the existing job, so
  a mutator that changes the type, periodic or parameterized setting of an
  existing job fails `job plan` as it would fail `job run`.
- [ ] The coarse ACL check moves ahead of the external stage so that an
  unauthorised caller cannot make the server send a job to a controller.
  Responses to unauthorised callers are unchanged: permission denied.
- [ ] `Job.Validate` needs only `read-job`. When a controller is
  configured, it calls controllers only for callers that hold `submit-job`
  in the namespace. For other callers it runs the built-in validators and
  returns a warning that the controllers were not run, so a read-only
  token cannot send jobs to controllers.
- [ ] `Job.Plan` gains the check that the request namespace matches the
  job's namespace, which `Register` and `Validate` already have, so a
  caller cannot pass the ACL check in one namespace with a job that claims
  another. `Job.Validate` gains a guard for a request without a job.
- [ ] `Job.Revert` registers through an unexported internal helper that sets
  the operation `revert` on the server. The operation is never read from a
  field of `JobRegisterRequest`, so a caller cannot claim a revert to skip
  controllers that leave `revert` out of their operations.
- [ ] Reverts report the operation `revert`.
  Mutators and validators run, so the restored version gets today's rules;
  a newly added validator can therefore block a manual revert. A
  controller that must never block a rollback leaves `revert` out of its
  operations (US-003).
- [ ] A re-submission that changes nothing (`Register` finds no spec
  change) writes no job version, so it has no stored record and no event,
  only a log line (US-008).

### US-005: Scale and Dispatch
**Description:** As an operator, I want controllers to cover every path that
changes a job so that a rule such as a maximum count cannot be bypassed with
`job scale` or `job dispatch`.

**Acceptance Criteria:**
- [ ] `Job.Scale` builds the candidate job (the existing job with the new
  count, as it does today before the Raft write) and runs only the external
  validators on it. A rejection fails the scale request with the violations.
- [ ] `Job.Scale` runs no mutators, external or built-in. A scale changes
  only the count; a mutator that changed anything else would create a job
  version the user did not ask for, and the autoscaler would create such
  versions on every scale.
- [ ] `Job.Scale` runs no built-in validators, as today. The stored job
  passed them at register, and they check the job against the server's
  current configuration (for example `jobVaultHook` fails a job whose Vault
  cluster has since been disabled). Running them on scale would block an
  urgent scale-up of a healthy job for a reason the count change did not
  cause.
- [ ] The scale request carries the previous and the new count for each
  changed group, so a controller can enforce count rules (maximum per
  namespace, minimum in production, GPU limits) and pass everything else.
- [ ] A controller that did not list `scale` in its operations (US-003) is
  not called for scale requests.
- [ ] **Decision:** only a scale request without a count (a scaling event
  only) skips controllers. Any request with a count, even one equal to the
  current count, runs the validators, because `Job.Scale` writes a new job
  version for it today, and no job version is written without admission.
- [ ] `Job.Scale` returns controller warnings in `reply.Warnings`, which
  `JobRegisterResponse` already has, and `job scale` and `job dispatch`
  print warnings.
- [ ] `Job.Scale` checks `sentinel-override` when `PolicyOverride` is set,
  which it does not do today (US-004 step 2).
- [ ] **Decision:** `Job.Dispatch` runs only the external validators, like
  Scale, on the dispatched child job after Wander has set its ID, parent ID,
  dispatch meta and payload. It runs no mutators and no built-in hooks, so
  with no controller configured Dispatch behaves exactly as today (FR-13).
  - No built-in validators: `jobValidate` refuses any job with a payload,
    and `jobVaultHook` would fail a healthy parameterized job whose Vault
    cluster has since been disabled, or that uses Vault policies, because a
    dispatch request carries no Vault token.
  - No mutators: a dispatched job is an instance of a parent that was
    admitted at register. A mutator would make children differ from their
    parent, could change the payload or meta after they were checked
    against `meta_required` and `meta_optional`, and would need the
    volume, CSI and Consul checks that `Job.Dispatch` does not run.
  - The coarse ACL check on Dispatch stays `dispatch-job`.
- [ ] `JobDispatchResponse` and `api.JobDispatchResponse` gain a `Warnings`
  field (additive), so controller warnings and skips under
  `failure_policy = "ignore"` reach the caller.
- [ ] The operation in the request is `scale` or `dispatch`, so controllers
  can tell these paths apart.
- [ ] Two server-internal paths that write job versions do not run
  controllers, on purpose:
  - periodic child launches (`Server.DispatchJob` in `nomad/periodic.go`,
    from the cron timer and from `Periodic.Force`): they instantiate a
    parent that was admitted at register and carry no new input;
  - deployment auto-revert (`nomad/deployment_watcher_shims.go`): it has no
    caller, and a rollback to a stable version must not be blocked by a
    policy added since.
  A changed policy reaches these jobs when the parent is next registered.

### US-006: What the controller receives
**Description:** As an operator, I want controllers to see who submits a job
without seeing credentials.

**Acceptance Criteria:**
- [ ] The request context carries the namespace, region, operation, and
  whether the call is a dry run (`plan`, `validate`).
- [ ] It carries the caller's identity. Four cases are told apart:
  - an ACL token: accessor ID, name, type, policy names and role names;
  - a workload identity (`AuthenticatedIdentity.Claims`), as an autoscaler
    or CI task uses for `job scale` or `job dispatch`: namespace, job ID,
    allocation ID, task name and the resolved policy names;
  - anonymous: ACLs enabled, no token (`structs.AnonymousACLToken`);
  - ACLs disabled.
  Never the secret ID or the JWT.
- [ ] **Decision:** it carries `PolicyOverride` only after the
  `sentinel-override` check in step 2 has passed. `PolicyOverride` never
  bypasses an external controller; a controller may use it, for example to
  turn a soft rule into a warning.
- [ ] `Job.VaultToken` and `Job.ConsulToken` stay on the server's in-memory
  job throughout the pipeline. They are left out only of the JSON copy
  sent to each controller, for the job and for the existing version.
- [ ] After each mutator's patch is applied and converted (US-007), the
  submitted tokens are copied back from the job before the patch, never
  from a patch. So `jobVaultHook` in step 7 still sees `VaultToken`, and
  `Job.Register` uses both tokens for its checks and clears them before
  the Raft write, as it does today. A job that submits a token and passes
  through a mutator is admitted exactly as it would be without
  controllers.
- [ ] The operator documentation states that a controller sees the rest of
  the job, including secrets in `env`, `template` data and `meta`, and must
  be trusted like the server.

### US-007: Mutation guards
**Description:** As an operator, I want Wander to reject controller changes
that would change a job's identity, whatever the controller's failure
policy.

**Acceptance Criteria:**
- [ ] A patch that changes `ID`, `Namespace`, `Region`, `ParentID`,
  `Dispatched`, `DispatchIdempotencyToken`, `NomadTokenID`, `VaultToken` or
  `ConsulToken` fails the submission with an error naming the controller
  and the path. The token fields are guarded even though the controller
  never sees them: a patch that adds one would let a controller give the
  job Vault or Consul rights the submitter does not have.
- [ ] A patch that changes a field the server maintains fails the
  submission the same way: `Version`, `Stable`, `Status`,
  `StatusDescription`, `CreateIndex`, `ModifyIndex`, `JobModifyIndex` and
  `SubmitTime`. A patch may change only the job definition. The state store
  keeps a submitted `Version` that is higher than the existing one, and
  treats a lower one as a revert and may attach that old version's
  submitted source; a patched `Stable = true` would make an unproven
  version an auto-revert target. The other fields are overwritten by the
  server, so a patch to them would only put a change that never happened
  into the audit record.
- [ ] Fields that the submitter could set themselves, or that a check after
  admission covers, stay mutable: for example `Name`, `Priority`, `Meta`,
  `Stop`, volumes and `vault` blocks. `validateJobUpdate` still refuses a
  type, periodic or parameterized change of an existing job, and the
  volume, CSI, Vault and Consul checks run on the final job.
- [ ] On `dispatch`, `Payload`, `ParameterizedJob` and the dispatch `Meta`
  are refused too. No mutator runs on dispatch today (US-005); the guard
  keeps that true if mutators are ever added there.
- [ ] An empty patch leaves the server's `structs.Job` untouched: no
  conversion to JSON and back.
- [ ] After a non-empty patch, the patched `api.Job` is converted back to
  `structs.Job`, and the server copies from the job before the patch every
  field that is guarded or that `api.Job` does not carry. At least:
  `ParentID`, `Dispatched`, `DispatchIdempotencyToken`, `NomadTokenID`,
  `VaultToken`, `ConsulToken`, `ConsulNamespace`, `Version`, `Stable`,
  `Status`, `StatusDescription`, `CreateIndex`, `ModifyIndex`,
  `JobModifyIndex` and `SubmitTime`. The list is kept in one place and a
  test fails when `structs.Job` gains a field that is neither converted nor
  copied.
- [ ] The guard checks the patch operations, not only their paths:
  - a patch on the root (`path` is empty) is refused;
  - both `path` and, for `move` and `copy`, `from` are checked;
  - the top-level segment is compared case-insensitively, because Go's
    JSON decoder matches field names case-insensitively: a patch that adds
    `/namespace` would otherwise overwrite `Namespace`.
- [ ] After decoding, the server compares every guarded field, including
  `ID`, `Namespace` and `Region`, with the job before the patch, and fails
  the submission on any difference. This check is the real guarantee; the
  path checks above give a clear error earlier.
- [ ] A patch has at most 1,000 operations, and the patched document may
  not exceed `max_message_size`, so repeated `copy` operations cannot blow
  up memory.
- [ ] Converting the patched job never crashes the server. The conversion
  package returns an error, which fails the submission, on nil list
  entries (`TaskGroups: [null]`, `Tasks: [null]`, services, checks,
  templates, artifacts and the like), on missing required pointer fields
  that `Canonicalize` does not default, and on an unknown volume type,
  which today is silently dropped. The call is also wrapped in a panic
  recovery that fails the request.
- [ ] A patch that does not apply, or produces a job that cannot be
  decoded, fails the submission.
- [ ] A job too large to send within the controller's message size limit,
  or that cannot be encoded, fails the submission. It is never sent partly
  or without its body.
- [ ] `failure_policy = "ignore"` does not apply to any of these cases.

### US-008: Admission audit record
**Description:** As an auditor, I want one record per admission so that I
can see which controller changed or rejected what.

**Acceptance Criteria:**
- [ ] Every admission produces one record: request ID, job ID, namespace,
  resulting job version, operation and the caller: the token's accessor
  ID, or for a workload identity its namespace, job ID, allocation ID and
  task name, or `anonymous`, or `acl-disabled`.
- [ ] **Decision:** no record is written when no controller is configured
  (FR-13 stays exact, and such clusters stay downgradeable), and none when
  no configured controller takes the operation (for example `scale`). A
  record is written when a controller that takes the operation was skipped
  through `skip_namespaces`, with the result `skipped`.
- [ ] Per controller, the record holds its name, configuration fingerprint,
  result (`allowed`, `rejected`, `warned`, `skipped`, `error`) and
  duration. Per mutator it holds the patch operations and paths. Per
  validator it holds the violation codes.
- [ ] The record never contains a job value, a patch value or a token.
- [ ] The paths in one record are capped at 100, with a count of the ones
  left out. Each path is capped at 512 bytes, violation codes at 50 per
  controller and 128 bytes each, and the whole record at 64 KiB; anything
  cut is counted.
- [ ] Paths are stored in stable form against the final job, not as patch
  positions, because later mutators can shift list positions. One grammar
  is used by US-008 and US-014: RFC 6901 pointers in which groups, tasks
  and services are addressed by name, for example
  `/TaskGroups/web/Tasks/app/Env/DB_PASSWORD`. Names containing `/` or `~`
  are escaped as `~1` and `~0`. Map keys are already stable. Unnamed list
  entries get a position plus a short content fingerprint.
- [ ] For an admitted write, the record travels as an optional `Admission`
  field of the `JobRegisterRequest` that writes the job version (register,
  revert, scale and dispatch all use it). The FSM stores it in its own
  state table keyed by namespace, job ID and version, like
  `job_submission` (`nomad/state/schema.go`), in the same transaction as
  the job. It is not a field on `structs.Job`, so `Job.SpecChanged` and
  `job plan` diffs are unaffected. It is deleted when `upsertJobVersion`
  evicts an old version and when the job is purged (`job_submission` is
  only deleted on purge today, so it is no model for this), and it is
  included in snapshot and restore, so records survive a server restoring
  from a snapshot. (`job_submission` itself is not in snapshots today.)
- [ ] Every server builds the audit event from that Raft apply, as it does
  for `JobRegistered` today (`nomad/state/events.go`), so every server's
  event stream carries the same event at the same index. No server emits
  an admission event outside the Raft apply.
- [ ] The event is emitted only when a record is inserted, never when one is
  evicted or purged. It sets `Namespace` and `Key` (the job ID), so the
  event stream's namespace filter applies.
- [ ] The event has its own topic, `JobAdmission`, with the event type of
  the Raft message (`JobRegistered`). Events on the `Job` and `Evaluation`
  topics are unchanged, so consumers that call `event.Job()` on every
  `Job` event keep working. Subscribing to `JobAdmission` needs `read-job`
  on the namespace; the event stream's ACL check gains the new topic.
- [ ] The server that handled the write also logs the record.
- [ ] Rejections are not written to Raft: a rejected job has no Raft entry,
  and writing one per rejection would let anyone with `submit-job` load
  every server's log and snapshots. The handling server logs a rejection
  at info level with the request ID, the controller names and the
  violation codes, never the violation messages, which may quote job
  values. The metrics count it. A
  controller that needs a durable rejection record keeps its own, linked
  by the request ID.
- [ ] Plan and Validate are dry runs: no Raft write, no event, a debug log
  line only.
- [ ] In a mixed-version region, older servers would drop the unknown
  field and their event streams would differ. The leader writes the record
  only once every server in the region is new enough, using the same kind
  of version gate as `jobWorkloadIdentityVersionHook`. Until then,
  controllers still run and their decisions still apply; the record is
  logged only, with a warning that the audit event is held back.
- [ ] **Decision:** once a record has been written, downgrading to a
  version without this feature is unsupported. Records are in snapshots as
  a new snapshot type, and an older server stops with `Unrecognized
  snapshot type` (`nomad/fsm.go`) on a type it does not know. The upgrade
  guide says so. The version gate above ensures no record exists while an
  older server is still in the region.
- [ ] A re-submission without spec change writes no job version and
  therefore no record and no event; it is logged only.
- [ ] Metrics count calls per controller and result, and time each call.
- [ ] Metrics use the prefix `wander.admission`.
- [ ] The documentation states that paths can contain names, such as
  `/TaskGroups/web/Tasks/app/Env/DB_PASSWORD`, but never values.

### US-009: Failure policy and recovery
**Description:** As an operator, I want submissions to fail when a
controller cannot answer, and a documented way back when the controller is
itself a Wander job.

**Acceptance Criteria:**
- [ ] `failure_policy` is `fail` (default) or `ignore`, per controller. It
  applies to both calls of a controller.
- [ ] Under `fail`, a timeout, transport error, malformed response, or a
  plugin that is down or restarting fails the submission with an error
  naming the controller.
- [ ] Under `ignore`, those cases skip the controller. A skipped mutator's
  patch is not applied. A skipped validator counts as no violations.
- [ ] Every skip is logged, counted in a metric, recorded in the audit
  record, and returned to the submitter as a warning that names the
  controller.
- [ ] A rejection by a validator is a verdict, not a failure. No policy
  ignores it.
- [ ] A mutator failure stops the pipeline. Validator failures are
  collected with the violations.
- [ ] `admission.total_timeout` (default 10s) bounds one admission. Config
  load warns when the sum of the controllers' timeouts exceeds it.
- [ ] Plan, Validate, Scale and Dispatch apply the same rules as Register,
  so `job plan` predicts what `job run` does.
- [ ] HTTP status codes are the same on every endpoint: a rejection by a
  validator or a guard is a coded 400 error that lists the violations; a
  technical failure under `fail` is a 500 error naming the controller.
  `Job.Validate` keeps its existing shape: violations go into
  `ValidationErrors` with HTTP 200, and a technical failure is an RPC error
  (HTTP 500).
- [ ] `skip_namespaces` lists namespaces a controller is not called for.
  There is no token or flag that bypasses a controller.
- [ ] The operator guide has a recovery runbook for a controller that runs
  as a Wander job and is down: add its namespace to `skip_namespaces`,
  reload, redeploy the controller, restore the configuration.

### US-010: Configuration consistency across servers
**Description:** As an operator, I want to see when servers enforce
different controllers, because the rules would change silently when
leadership moves.

**Acceptance Criteria:**
- [ ] Each server computes a fingerprint over its admission configuration:
  controller names in order, plugin checksums, `user`, `env`, failure
  policies, timeouts, `max_message_size`, skipped namespaces,
  `admission.total_timeout`, and in phase 2 `address` and the TLS
  fingerprints. `env` matters because it can point two servers at
  different policy files.
- [ ] The fingerprint is published as the server gossip tag
  `wander_admission` and is visible in `server members -verbose`. The tag
  holds the first 16 hex characters of the SHA-256, because Serf limits all
  tags of a member to 512 bytes together and servers already set 16 tags.
  With no controller configured the tag is absent.
- [ ] On reload the server updates its tags with `SetTags`, keeping all
  other tags, so peers see the change.
- [ ] A server that sees a peer in the same region with a different
  fingerprint, or with the tag where it has none or the reverse, logs a
  warning naming the peer, at start and after each reload. Peers in other
  regions are not compared. Tag changes arrive as `serf.EventMemberUpdate`,
  which `nomad/serf.go` ignores today; the check handles it.

### US-011: Documentation
**Description:** As an operator, I want to know how to run and secure
controllers.

**Acceptance Criteria:**
- [ ] An operations guide covers configuration, the pipeline order, the
  failure policy, the recovery runbook and the security model, including
  what a controller can see.
- [ ] A protocol guide for controller authors covers roles, patches,
  determinism (a second run over its own output gives an empty patch) and
  concurrency.
- [ ] An example runs NACP as a plugin.

### Phase 1: admission markers

### US-014: Admission summary per job version
**Description:** As a job owner, I want to see which parts of a stored job a
controller provided, after logs and events are gone.

Logs rotate and stay on the server that handled the write. The event stream
keeps 100 events per server by default, in memory. Since US-008, Wander
stores the admission record per job version, but no command shows it.

**Acceptance Criteria:**
- [ ] The summary is read from the US-008 record of each job version. This
  story adds no new storage and no new Raft data.
- [ ] Each path has one owner: the last controller that wrote it.
- [ ] A read endpoint returns the record of one job version:
  `GET /v1/job/:job_id/admission?version=N` (default: the latest version),
  with `api.Jobs().Admission(jobID string, version *uint64, q
  *QueryOptions)`. A nil version means the latest; a plain integer would
  make version 0, a job's first version, ambiguous. The response lists the
  controllers that ran with their results, and per changed path its owner
  and whether it was added, changed or removed. No values. Reading it needs
  `read-job` on the namespace. A version without a record returns 404.
- [ ] **Decision:** the submitted source and the stored job stay separate.
  Wander stores both per version; after a mutation they differ (the source
  says `count = 3`, a mutator added a `team` label). The source is never
  changed or annotated, so it can be saved and submitted again, which runs
  the controllers again.
- [ ] When a version has no submitted source (API or Terraform submissions,
  or after a snapshot restore), the UI already shows the stored job; the
  notice and markers then render directly on it.
- [ ] The UI Definition tab keeps showing the submitted source, as today
  (`ui/handlers/jobs.go`). When the version's record shows changes, the tab
  shows a notice ("N fields were changed by admission controllers") and a
  switch to the stored job, rendered with markers: added blocks "added by
  <controller>", changed fields "changed by <controller>", no old values.
  Removals are listed separately.
- [ ] `job inspect` keeps printing the stored job unchanged on stdout, so
  its output stays machine-readable. When the version's record shows
  changes, the CLI prints a one-line note on stderr ("2 fields changed by
  admission controllers; see job inspect -admission"). The JSON gains no
  field. `job inspect -admission` prints the record and supports `-json`
  and `-t`. The note costs one extra request; a 404 or 403 from it, or an
  older server without the endpoint, is ignored silently. With `-json` or
  `-t` the note is not printed.
- [ ] **Decision:** markers cover only external controllers. What the
  built-in mutators add is not marked: canonicalisation touches nearly
  every field and would bury the controller changes.
- [ ] `job plan` marks controller changes in its diff ("added by nacp"):
  `JobPlanResponse` gains an additive admission summary of the dry run, and
  the CLI and UI render it next to the diff.

### Phase 2: remote controllers

### US-012: Remote controllers over mutual TLS
**Description:** As an operator, I want to call a controller run by another
team or scaled apart from the servers.

**Acceptance Criteria:**
- [ ] A controller with `address` and a `tls` block, instead of `plugin` and
  `sha256`, is called over gRPC with the same `wander.admission.v1`
  service.
- [ ] Mutual TLS is mandatory. There is no plain-text option.
- [ ] By default the controller's certificate is verified against the CA the
  cluster's TLS configuration already trusts. A per-controller `ca_file` is
  optional. The system roots are never used.
- [ ] `server_name` and `pin_sha256` restrict the accepted certificate.
  When the controller is verified against the cluster CA, at least one of
  them is required, because that CA also issues the client agents'
  certificates.
- [ ] Wander presents a client certificate, the server's own TLS
  certificate unless the block names another.
- [ ] Without cluster TLS, a remote controller must name `ca_file`,
  `cert_file` and `key_file`; otherwise validation fails.
- [ ] When the server's TLS certificate is rotated on reload, connections
  to remote controllers use the new client certificate.
- [ ] The agent refuses to start, and a reload is rejected, if a CA,
  certificate or key file is writable by group or others, or a key file is
  readable by group or others. Their
  fingerprints are logged at start and on reload and are part of the
  configuration fingerprint.
- [ ] Connections reconnect with backoff. Network time counts against the
  call timeout.

### US-013: Documentation for remote controllers
**Description:** As an operator, I want to know when to choose a remote
controller over a plugin.

**Acceptance Criteria:**
- [ ] The operations guide compares plugin and remote controllers and shows
  a remote NACP example with mutual TLS.

## 5. Functional requirements

- FR-1: Admission controllers are configured only in the server agent
  configuration, as an ordered list, and reload on SIGHUP.
- FR-2: A controller is a plugin binary (phase 1) or a remote gRPC service
  over mutual TLS (phase 2). Both speak `wander.admission.v1`.
- FR-3: Before every start, the server copies the opened plugin binary into
  a runtime directory only the agent can write to, verifies the checksum of
  the copy and executes the copy. Plugins start with an empty environment
  plus configured entries, and are supervised.
- FR-4: Controller files, `plugin_dir` and every directory above it that
  are writable by group or others, or owned by anyone other than root or
  the agent user, stop the agent from starting and fail a reload.
- FR-5: Controllers report their roles at start. The server calls `Mutate`
  for controllers with the `mutate` role and `Validate` for those with the
  `validate` role.
- FR-6: Pipeline order: canonicalizer, request checks (coarse ACL,
  `sentinel-override`, load shedding), preserved counts,
  external mutators in configured order, canonicalizer, built-in mutators,
  built-in validators, then external validators if the built-ins passed.
- FR-7: `Job.Register`, `Job.Revert`, `Job.Plan` and `Job.Validate` run the
  pipeline. `Job.Scale` and `Job.Dispatch` run external validators only, no
  mutators and no built-in hooks. Periodic launches and deployment
  auto-revert run no controllers. A controller is called only for the
  operations it reports (all, if it reports none).
- FR-8: Mutations are RFC 6902 JSON patches. Patches that change identity
  fields, `VaultToken` / `ConsulToken`, or fields the server maintains
  (`Version`, `Stable`, status and index fields, `SubmitTime`) fail the
  submission regardless of failure policy. The guard checks `path` and
  `from` case-insensitively, refuses root patches, bounds patch size, and
  compares every guarded field after decoding. Conversion errors never
  crash the server.
- FR-9: The job is sent as Wander `api.Job` JSON without `VaultToken` and
  `ConsulToken`, with the submitter's identity but never a secret. The
  tokens stay on the server's job and are copied back after each patch, so
  the built-in Vault and Consul checks see them.
- FR-10: `failure_policy` covers technical failures only and defaults to
  `fail`. Skips are logged, counted and returned as warnings.
- FR-11: Every admitted write carries an audit record, without values, in
  its Raft entry and in snapshots. Every server derives the same
  `JobAdmission` event from it. Rejections, dry runs and unchanged
  re-submissions are logged and counted only. Downgrade is unsupported once
  a record exists.
- FR-12: Each server publishes a fingerprint of its admission configuration
  and warns about peers that differ.
- FR-13: With no controller configured, no controller is called, no
  admission record is written, and admission behaves as before except for
  the changes listed under "Behaviour changes with no controller
  configured" in section 7.

## 6. Non-goals

- A policy engine in Wander. Policies live in controllers.
- HTTP as a transport.
- Configuring controllers through the API.
- A per-job or per-token way to bypass a controller.
- A per-controller ordering strategy.
- Admission for namespaces, variables, volumes or ACL objects. The protocol
  leaves room for other object kinds.
- Admission for job deregistration (a later PRD).
- Admission for periodic child launches and deployment auto-revert.
- Mutators on Scale and Dispatch.
- Sending the dispatch payload to controllers.
- Per-violation enforcement levels (deny, warn, audit). Violations and
  warnings are enough for this release; levels can be added to the
  protocol later.
- Server-side caching of controller decisions.

## 7. Technical considerations

- **Conversion:** the server holds `structs.Job`. It encodes the job as the
  HTTP API already does, which decodes as `api.Job`. The reverse direction
  needs `ApiJobToStructJob`, which lives in `command/agent`. It moves to a
  package that `nomad/` can import, with no behaviour change. It was
  written for fresh submissions and does not carry every `structs.Job`
  field, which is why US-007 copies the rest from the job before the patch
  and skips the round trip for empty patches. A round-trip test covers
  `Job.SpecChanged()` stability, including numbers in `Task.Config`, which
  JSON decodes as `float64`.
- **Hook interfaces:** `jobMutator` and `jobValidator` gain a request
  context argument (operation, namespace, identity). Built-in hooks ignore
  it. External controllers are adapters that satisfy the same interfaces.
- **Determinism:** controllers run in RPC handlers before the Raft write,
  never in the FSM. A controller that returns different patches for the
  same job creates new job versions on every run; the protocol guide and
  the conformance kit address this.
- **Version skew:** a controller decodes the job into whatever `api.Job` it
  was built against. A patch built by comparing its own input and output
  never touches fields it does not know, so they survive. A full-document
  response would drop them, which is why the protocol uses patches.
- **Leader only:** admission runs on the server that handles the write after
  forwarding, so each controller is called once per write.
- **Behaviour changes with no controller configured:** none for Dispatch.
  Small ones elsewhere, accepted by the maintainers: `PreserveCounts`
  moves ahead of validation and can now fail with a retryable conflict
  (US-004),
  `Job.Plan` gains the namespace check and `validateJobUpdate`,
  `Job.Scale` gains the `sentinel-override` check, and the
  `sentinel-override` and load-shedding checks move ahead of admission.
- **Audit through Raft:** events in Wander are derived from Raft applies,
  so each server's stream is the same. The admission record therefore
  rides in the `JobRegisterRequest` that writes the job, as `Submission`
  and `Eval` already do, and gets its own table and event topic. An event
  emitted by the leader alone would be missing on followers and lost when
  the leader fails between the Raft commit and the emit.
- **Plugin runtime:** a plugin is a long-lived child process. A call is a
  gRPC request over a local socket, in the order of tens to hundreds of
  microseconds. The controller's own work dominates. Admission runs once
  per job write, not per allocation.
- **Naming:** new configuration, the protocol package, the handshake cookie,
  the gossip tag and the event type use Wander names, as
  `docs/compatibility-boundary.md` requires.
- **Security review:** this is security-sensitive. Before merge it needs
  `norman secure` and a threat model covering controller impersonation,
  swapped binaries, guard bypass through patches, secrets in audit output
  and lockout.
- **Testing:** a synthetic test controller, built in the test suite, covers
  patch application, rejection, every failure-policy case, guard paths,
  ordering, Scale and Dispatch, checksum mismatch, a binary swapped between
  check and start, environment isolation, restart, selective restart on
  reload, and fingerprint mismatch between servers.

## 8. Success metrics

- With no controller configured, the existing job endpoint tests pass
  unchanged, including every Dispatch and Scale test.
- With the synthetic controller configured as a plugin, CI shows that:
  - a mutation is applied and the built-in mutators still run after it;
  - a rejection fails `job run`, `job plan`, `job scale` and `job dispatch`;
  - a plugin whose binary changed on disk is not started;
  - a crashed plugin under `fail` fails submissions, and under `ignore`
    returns a warning;
  - each register produces one `JobAdmission` event with the same index
    on every server, and it contains no value;
  - a rejection produces a log line and a metric, but no Raft write;
  - with an older server in the region, admission still runs and no
    record is written;
  - a job with a `VaultToken` passes `jobVaultHook` after a mutator ran;
  - a dispatch whose parent uses Vault policies succeeds with a validating
    controller configured;
  - patches to `/namespace`, the root, or `move` from `/ID` are refused;
  - a patch producing `TaskGroups: [null]` fails the request without
    crashing the server;
  - a binary swapped after the hash is never executed.
- NACP runs as a plugin against a Wander dev cluster with its existing OPA
  policies unchanged, except policies that read proxy-only inputs: Wander
  RPCs carry no `clientIP`, and the identity has no token expiry, global
  flag or role IDs.
- The recovery runbook is exercised in an end-to-end test.

## 9. Resolved questions

Answered in the review of PR #223:

1. Phase 2 ships in a later release than phase 1.
2. Violations and warnings are enough for this release. Enforcement levels
   can be added to the protocol later.
3. `Job.Dispatch` sends the payload size and the dispatch meta, not the
   payload.
4. Moving the coarse ACL check ahead of the external stage is fine for
   `Job.Validate` too.
5. US-014 stays in this PRD. It also answers how the submitted source and
   the stored job are shown.
6. Markers do not include what the built-in mutators add, and `job plan`
   marks controller changes (US-014).

No questions are open.
