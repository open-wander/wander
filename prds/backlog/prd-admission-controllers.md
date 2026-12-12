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
- Controllers cannot be bypassed: every path that creates or changes a job
  version runs them, including `Job.Scale` and `Job.Dispatch`.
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
Phase 2 adds remote controllers on the same protocol. US-014 is optional and
can be cut or deferred without touching the rest.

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
- [ ] The configuration reloads on SIGHUP. A reload that fails validation
  keeps the previous controllers and logs the error.
- [ ] The agent refuses to start, and a reload is rejected, if `plugin_dir`
  or a plugin binary is writable by group or others.
- [ ] Each plugin's checksum is logged at start and on every reload.

### US-002: Plugin binary controllers
**Description:** As an operator, I want to run a controller as a local
plugin binary so that I do not need a separate service or certificates.

**Acceptance Criteria:**
- [ ] Plugins load only from `plugin_dir`. A symlink that leaves `plugin_dir`
  is refused.
- [ ] The binary's SHA-256 is compared with `sha256` before every start and
  every restart. A mismatch keeps the plugin stopped and is logged with
  both values.
- [ ] A plugin starts with an empty environment plus the handshake value
  and the entries in `env`. The server's environment, including
  `VAULT_TOKEN`, never reaches it.
- [ ] Optional `user` runs the plugin as another user. Startup fails with a
  fixed error if the server cannot switch to it.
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
  name.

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
  (`register`, `plan`, `validate`, `scale`, `dispatch`). An empty list means
  all. The server does not call a controller for an operation it left out,
  so a controller that has no rules about counts never adds latency to
  `job scale` or the autoscaler.
- [ ] A controller with no supported protocol version in common with the
  server is not used and is logged.
- [ ] `Mutate` and `Validate` receive an `AdmissionRequest`: request ID,
  object kind (`job`), operation, the job as Wander `api.Job` JSON, the
  existing version as `api.Job` JSON (empty on create), and the request
  context (US-007).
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
  2. the coarse ACL check: `submit-job` for Register and Plan, `read-job`
     for Validate
  3. external mutators, in configured order
  4. `jobCanonicalizer` again
  5. the remaining built-in mutators, in their existing order:
     `jobImplicitIdentitiesHook`, `jobConnectHook`, `jobExposeCheckHook`,
     `jobImpliedConstraints`, `jobNodePoolMutatingHook`
  6. all validators, external and built-in, on the final job. The built-in
     ones are `jobConnectHook`, `jobExposeCheckHook`, `jobVaultHook`,
     `jobNamespaceConstraintCheckHook`, `jobNodePoolValidatingHook`,
     `jobWorkloadIdentityVersionHook`, `jobValidate` and
     `memoryOversubscriptionValidate`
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
- [ ] A built-in hook added to `NewJobEndpoints` later joins step 5 (a
  mutator) or step 6 (a validator) without a change to this pipeline.
- [ ] Every validator runs even after one rejects the job, and all
  violations are returned together, as `admissionValidators` does today.
- [ ] A job cannot opt out of a controller. A controller that cares about
  some jobs only returns an empty patch and no violations for the others.
- [ ] Checks that depend on job content (volume mounts, CSI plugins, policy
  override) stay after admission, so they see what controllers added.
- [ ] The coarse ACL check moves ahead of the external stage so that an
  unauthorised caller cannot make the server send a job to a controller.
  Responses to unauthorised callers are unchanged: permission denied.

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
- [ ] A scale request that changes no count, such as a scaling event only,
  does not call controllers.
- [ ] `Job.Dispatch` runs the full pipeline (US-004) on the dispatched child
  job, after Wander has set its ID, parent ID and dispatch metadata.
- [ ] The operation in the request is `scale` or `dispatch`, so controllers
  can tell these paths apart.

### US-006: What the controller receives
**Description:** As an operator, I want controllers to see who submits a job
without seeing credentials.

**Acceptance Criteria:**
- [ ] The request context carries the namespace, region, operation, and
  whether the call is a dry run (`plan`, `validate`).
- [ ] It carries the submitting token's accessor ID, name, type, policy
  names and role names, or that ACLs are disabled. Never the secret ID.
- [ ] `Job.VaultToken` and `Job.ConsulToken` are removed from the job and from
  the existing version before either is sent.
- [ ] After the last controller, the server puts back the submitted
  `VaultToken` and `ConsulToken` on the final job, from the original
  request and never from a patch. `Job.Register` then uses them for its
  Vault and Consul permission checks and clears them before the Raft write,
  as it does today. A job that submits a token and passes through a mutator
  is admitted exactly as it would be without controllers.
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
  resulting job version, operation and the submitter's accessor ID.
- [ ] Per controller, the record holds its name, configuration fingerprint,
  result (`allowed`, `rejected`, `warned`, `skipped`, `error`) and
  duration. Per mutator it holds the patch operations and paths. Per
  validator it holds the violation codes.
- [ ] The record never contains a job value, a patch value or a token.
- [ ] The paths in one record are capped at 100, with a count of the ones
  left out.
- [ ] Paths are stored in stable form against the final job, not as patch
  positions, because later mutators can shift list positions. Groups,
  tasks and services are addressed by name. Map keys are already stable.
  Unnamed list entries get a position plus a short content fingerprint.
- [ ] For an admitted write, the record travels as an optional `Admission`
  field of the `JobRegisterRequest` that writes the job version (register,
  revert, scale and dispatch all use it). The FSM stores it in its own
  state table keyed by namespace, job ID and version, like
  `job_submission` (`nomad/state/schema.go`), in the same transaction as
  the job. It is not a field on `structs.Job`, so `Job.SpecChanged` and
  `job plan` diffs are unaffected. It is removed with its job version and
  included in snapshot and restore.
- [ ] Every server builds the audit event from that Raft apply, as it does
  for `JobRegistered` today (`nomad/state/events.go`), so every server's
  event stream carries the same event at the same index. No server emits
  an admission event outside the Raft apply.
- [ ] The event has its own topic, `JobAdmission`, with the event type of
  the Raft message (`JobRegistered`). Events on the `Job` and `Evaluation`
  topics are unchanged, so consumers that call `event.Job()` on every
  `Job` event keep working. Subscribing to `JobAdmission` needs `read-job`
  on the namespace; the event stream's ACL check gains the new topic.
- [ ] The server that handled the write also logs the record.
- [ ] Rejections are not written to Raft: a rejected job has no Raft entry,
  and writing one per rejection would let anyone with `submit-job` load
  every server's log and snapshots. The handling server logs a rejection
  at info level with the request ID, and the metrics count it. A
  controller that needs a durable rejection record keeps its own, linked
  by the request ID.
- [ ] Plan and Validate are dry runs: no Raft write, no event, a debug log
  line only.
- [ ] In a mixed-version region, older servers would drop the unknown
  field and their event streams would differ. The leader writes the record
  only once every server in the region is new enough, using the same kind
  of version gate as `jobWorkloadIdentityVersionHook`. Until then,
  controllers still run and their decisions still apply; the record is
  logged only, with a warning that the audit event is held back. It is not
  carried as a new Raft message type, so a downgrade drops only the
  records.
- [ ] Metrics count calls per controller and result, and time each call.
- [ ] The documentation states that paths can contain names, such as
  `/TaskGroups/0/Tasks/0/Env/DB_PASSWORD`, but never values.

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
  controller names in order, plugin checksums, failure policies, timeouts
  and skipped namespaces.
- [ ] The fingerprint is published as a server gossip tag and is visible in
  `server members -verbose`.
- [ ] A server that sees a peer with a different fingerprint logs a warning
  naming the peer, at start and after each reload.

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
- [ ] Optional `server_name` and `pin_sha256` restrict the accepted
  certificate.
- [ ] Wander presents a client certificate, the server's own TLS
  certificate unless the block names another.
- [ ] The agent refuses to start, and a reload is rejected, if a CA,
  certificate or key file is writable by group or others. Their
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

### Optional: admission markers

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
- [ ] `job inspect`, `job history` and the UI job Definition tab mark added
  blocks "added by <controller>" and changed fields "changed by
  <controller>", without old values. Removals are listed separately.
  Markers apply to the rendered job, never to the submitted source.
- [ ] Reading the summary needs `read-job` on the namespace.

## 5. Functional requirements

- FR-1: Admission controllers are configured only in the server agent
  configuration, as an ordered list, and reload on SIGHUP.
- FR-2: A controller is a plugin binary (phase 1) or a remote gRPC service
  over mutual TLS (phase 2). Both speak `wander.admission.v1`.
- FR-3: Plugin binaries are checksum-verified before every start, start
  with an empty environment plus configured entries, and are supervised.
- FR-4: Controller files that are writable by group or others stop the
  agent from starting and fail a reload.
- FR-5: Controllers report their roles at start. The server calls `Mutate`
  for controllers with the `mutate` role and `Validate` for those with the
  `validate` role.
- FR-6: Pipeline order: canonicalizer, coarse ACL check, external mutators
  in configured order, canonicalizer, built-in mutators, all validators on
  the final job.
- FR-7: `Job.Register`, `Job.Revert`, `Job.Plan`, `Job.Validate`,
  `Job.Scale` (external validators only, no mutators, no built-in hooks)
  and `Job.Dispatch` run the pipeline. A controller is called only for the
  operations it reports (all, if it reports none).
- FR-8: Mutations are RFC 6902 JSON patches. Patches that change identity
  fields, `VaultToken` / `ConsulToken`, or fields the server maintains
  (`Version`, `Stable`, status and index fields, `SubmitTime`) fail the
  submission regardless of failure policy.
- FR-9: The job is sent as Wander `api.Job` JSON without `VaultToken` and
  `ConsulToken`, with the submitter's identity but never a secret. The
  server restores the submitted tokens on the final job before its own
  Vault and Consul checks.
- FR-10: `failure_policy` covers technical failures only and defaults to
  `fail`. Skips are logged, counted and returned as warnings.
- FR-11: Every admitted write carries an audit record, without values, in
  its Raft entry. Every server derives the same `JobAdmission` event from
  it. Rejections and dry runs are logged and counted only.
- FR-12: Each server publishes a fingerprint of its admission configuration
  and warns about peers that differ.
- FR-13: With no controller configured, admission behaves exactly as
  before.

## 6. Non-goals

- A policy engine in Wander. Policies live in controllers.
- HTTP as a transport.
- Configuring controllers through the API.
- A per-job or per-token way to bypass a controller.
- A per-controller ordering strategy.
- Admission for namespaces, variables, volumes or ACL objects. The protocol
  leaves room for other object kinds.
- Admission for job deregistration (a later PRD).
- Server-side caching of controller decisions.

## 7. Technical considerations

- **Conversion:** the server holds `structs.Job`. It encodes the job as the
  HTTP API already does, which decodes as `api.Job`. The reverse direction
  needs `ApiJobToStructJob`, which lives in `command/agent`. It moves to a
  package that `nomad/` can import, with no behaviour change.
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
  ordering, Scale and Dispatch, checksum mismatch, environment isolation,
  restart, and fingerprint mismatch between servers.

## 8. Success metrics

- With no controller configured, the existing job endpoint tests pass
  unchanged.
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
    record is written.
- NACP runs as a plugin against a Wander dev cluster with its existing OPA
  policies unchanged.
- The recovery runbook is exercised in an end-to-end test.

## 9. Open questions

1. Does phase 2 ship in the same release as phase 1, or later?
2. Should validators return enforcement levels (deny, warn, audit) per
   violation, or are violations and warnings enough for this release?
3. Should `Job.Dispatch` send the dispatch payload to the controller, or only
   its size and the dispatch metadata?
4. Is moving the coarse ACL check ahead of the external stage acceptable for
   `Job.Validate`, whose permission check today runs after the mutators?
5. Is US-014 in scope for this PRD, deferred, or dropped?
6. Should the per-version summary also mark what the built-in mutators add,
   and should `job plan` mark controller changes?
