# External admission controllers provenance

## Evidence rules

No source, tests, patches, changelogs, advisories or documentation of Nomad
releases after 1.6.5 were consulted, and nothing from Nomad Enterprise. Public
HashiCorp documentation is used for interface names only, as the clean-room
rule allows. There is no Nomad interface to be compatible with here: Nomad has
no external admission controllers, so nearly everything below is Wander's own
design rather than interface evidence.

## Interface evidence

Recorded 2026-12-28, names only:

- https://developer.hashicorp.com/nomad/docs/configuration/server : the shape
  of the server `admission` block follows the existing labelled-block
  convention of the server stanza. No admission keys exist upstream.
- https://developer.hashicorp.com/nomad/docs/configuration/plugin : the
  `plugin_dir` naming convention for a directory of plugin binaries.
- https://www.rfc-editor.org/rfc/rfc6902 : JSON Patch operations `add`,
  `remove`, `replace`, `move`, `copy` and `test`, and the `path` and `from`
  members.
- https://www.rfc-editor.org/rfc/rfc6901 : JSON Pointer grammar, including the
  `~0` and `~1` escapes and the `-` token for the position after the last array
  element.

## Prior art consulted

- The proposal and comments in Wander issue #192.
- NACP (https://github.com/mxab/nomad-admission-control-proxy): its own public
  design and documentation. It runs as a proxy in front of the HTTP API. No
  NACP source was copied; it is referenced as the example a wrapper targets and
  as evidence that operators already need this.
- Kubernetes admission webhooks, as public prior art for the mutate-then-
  validate order, the failure policy and the patch format. No Kubernetes code
  was used.

## Wander requirements

The authorised PRD (`prds/backlog/prd-admission-controllers.md`, merged in
#223) enumerates the configuration, the protocol, the plugin runtime, the
pipeline, the guards, the failure policy, the audit record, the gossip tag and
the summary surfaces. US-001 to US-014 and FR-1 to FR-13 are requirement
identifiers; they record desired Wander behaviour, not upstream behaviour.

Owner decisions, 2026-12-28:

- Implement phase 1 in full (US-001 to US-011 and US-014) as stacked pull
  requests, one per task. Phase 2, remote controllers over mutual TLS (US-012
  and US-013), ships in a later release.
- The audit record version gate names 0.4.0. A 0.3.0 gate would also be met by
  in-flight 0.3.0-dev servers, which drop the unknown field, as recorded on
  `minWanderVersionDrainAccessor`.

## Decisions

### Protocol

- The protocol is `wander.admission.v1`, in its own Go module `admission/`, so
  a controller implements it without depending on the server module. The
  `replace` directive in the root `go.mod` follows what `api/` already does.
- The service is `AdmissionService` with `Describe`, `Mutate` and `Validate`.
  The `Service` suffix satisfies buf's DEFAULT `SERVICE_SUFFIX` rule.
- There is no `type` key on a controller. What a controller does comes from the
  roles it reports in `Describe`, so a configuration does not go stale when a
  controller's rules change.
- `Describe` negotiates the protocol version. No version in common is a
  configuration error that fails startup and refuses a reload, rather than a
  controller that silently never runs.
- The go-plugin handshake is Wander's own, with the cookie key
  `WANDER_ADMISSION_PLUGIN_COOKIE` and a Wander-generated value, separate from
  the handshake in `plugins/base`.
- The gRPC service carries no go-plugin handshake data and no broker
  callbacks, so the same implementation can serve a network listener in
  phase 2 unchanged.

### Configuration

- Controllers are configured in the server agent configuration and nowhere
  else. No API call adds, changes or removes one. There is no per-job or
  per-token bypass: a bypass would make every rule advisory.
- Labelled blocks parse into an ordered slice with `hcl:",key"`, the pattern
  `ClientHostVolumeConfig` already uses, because HCL1 preserves file order for
  those and the list is a pipeline.
- Controllers merge across `-config` files by appending in file order rather
  than replacing, because an operator may want to split the pipeline across
  files. A duplicate name fails validation after the merge.
- `failure_policy` defaults to `fail`, because a controller that is down would
  otherwise silently stop enforcing the rules it exists for.
- The block is shaped so phase 2 adds `address` and `tls` as an alternative to
  `plugin` and `sha256`. A controller with both, or neither, fails validation
  now, so a configuration written for phase 2 fails with an error that says so
  rather than with an unknown key.

### Plugin runtime

- The server opens the configured binary once, copies the open file into a
  runtime directory under the agent data directory, hashes the copy and
  executes the copy. Hashing a path and then executing the path leaves a window
  in which the file can be swapped.
- The checksum is verified before every start and restart. A mismatch keeps the
  plugin stopped and routes calls through the failure policy.
- `plugin_dir`, every directory above it to `/`, and the binary are checked for
  ownership and for group or other write permission, as OpenSSH's `StrictModes`
  does. A directory with the sticky bit is accepted only when the entry below
  it is owned by root or the agent's user; the plugin directory itself has no
  entry below it on the walk, so the sticky bit does not excuse it. That
  ownership is read with `lstat`: the sticky bit protects an entry from the
  user who owns the entry, and for a symlink that is the owner of the link
  rather than of what it points at, who may retarget it at will. The checks
  live in `helper/pathperm`, shared with the existing host-volume plugin
  checks rather than copied.
- The staging directory a copy lives in is mode `0711`, so a controller with a
  `user` set can walk down to the binary it was told to run without being able
  to list the directory or write anything in it.
- A reload applies the whole admission configuration or none of it, including
  the settings that take effect per call rather than per process: a controller
  must never answer by a configuration the reload went on to reject, since the
  fingerprint its peers compare would then describe something else. The agent
  applies the admission configuration before it touches the log level, TLS or
  anything else, so an admission error leaves nothing else half applied.
- A plugin starts with an empty environment plus the handshake value and its
  `env`. `ClientConfig.SkipHostEnv` in go-plugin v1.5.2 is what makes this
  possible, which is why the dependency was moved from v1.4.10.
- A plugin never runs as root: `user` set to root, and `user` unset while the
  agent runs as root, both fail validation and refuse a reload.
- Every server starts its plugins, not only the leader, because every server
  can handle a job write.
- Plugin stderr is forwarded to the server log under the controller's
  configured name, sanitised, length capped and rate limited per controller,
  following `client/execplugin`.

### Pipeline

- The built-in mutators keep their existing order. Where the PRD lists them
  differently, the code is authoritative.
- External mutators run before the built-in mutators, and a canonicalisation
  pass runs between them, so a controller's addition is filled in like anything
  else. External validators run after the built-in validators and only when
  those found no violations.
- The operation is set by the server. `revert` is set by an unexported
  register helper and is never read from a field of `JobRegisterRequest`.
- `scale` and `dispatch` run external validators only. With no controller
  configured, dispatch is byte-for-byte what it was.
- Periodic launches and the deployment watcher's automatic revert run no
  controller: they replay a version that was already admitted.
- `validate` calls controllers only for a caller holding `submit-job`, and
  otherwise warns that they did not run, because `validate` is reachable with a
  weaker capability than a write.
- `ApiJobToStructJob` moved from `command/agent` into a new `jobconv/` package
  because `nomad/` cannot import `command/agent` without a cycle. A strict
  variant was added that errors instead of dropping an unknown volume type or
  panicking on a nil list entry; the lenient original is unchanged, so the HTTP
  path behaves as before.

### Mutation guards

- A controller may not change what a job is, who submitted it, the secrets it
  carried or the bookkeeping the server owns. The guarded list is in
  `nomad/admission/guard.go`; `dispatch` guards the child's payload,
  parameters and dispatch meta as well.
- Guards check operations as well as paths: a root patch is refused, `from` is
  checked for `move` and `copy`, and the top-level segment is compared
  case-insensitively.
- A patch is bounded at 1,000 operations and the patched document at the
  controller's `max_message_size`. The request on the way out is bounded by the
  same setting and checked before anything is sent: gRPC would refuse an
  oversized message itself, which would arrive as a controller that could not
  be asked and would then be excused under `failure_policy = "ignore"`, so a
  submitter could pad a job past the limit to get it admitted unexamined. The
  refusal is a violation, like a guarded path, and no policy excuses it.
- An empty patch leaves the job untouched with no round trip at all.
- A `test` operation changes nothing, so it is not recorded as a change and
  does not make a controller a mutator. A `copy` records only what it wrote: it
  leaves the field it read exactly as it was, unlike a `move`.
- A nil entry in a typed list is refused, because the lenient conversion would
  dereference it. A JSON null inside an untyped bag — a task's `config`, a
  scaling policy — is not: the lenient conversion carries it through, a driver
  or policy reader is entitled to see it, and refusing it would turn a job the
  HTTP API accepts into a refused patch as soon as a controller touched an
  unrelated field.
- After a non-empty patch the job is converted back inside a panic recovery,
  every guarded field is restored from the job as it was, and every guarded
  field is then compared and any difference fails the request. The comparison,
  not the path list, is the actual guarantee.
- Every field of `structs.Job` is either restored or listed as mutable, checked
  by a reflection test over the type, so a field added later cannot be quietly
  lost or quietly left open.
- None of the guards are subject to `failure_policy`: a refused patch is the
  job's problem, not the controller's availability.

### Audit record

- The record stores paths, codes, controller names, the caller, the
  configuration fingerprint and durations. It never stores a value or a token,
  because anyone with `read-job` on the namespace can read it.
- Paths use the RFC 6901 grammar with groups, tasks and services addressed by
  name. An unnamed list entry gets its position plus the first eight hex
  characters of a SHA-256 of its JSON, separated by a full stop, which is a
  plain pointer token character and so keeps the grammar valid.
- Caps: 100 paths of 512 bytes, 50 violation codes of 128 bytes per controller,
  64 controllers, and 64 KiB for the whole record. Anything cut is counted, and
  the counts are reported, so a truncated record never reads as a complete one.
  Capping runs before validation, so a path a controller produced that the
  grammar does not accept costs the entry rather than the job.
- The record travels as an optional `Admission` field of
  `JobRegisterRequest`. `Job.register` clears the field on entry, so a direct
  RPC cannot supply one.
- The FSM stores it in a `job_admission` table in the same transaction as the
  job, keyed by namespace, job ID and version, modelled on `job_submission`.
  It is not a field of `structs.Job`, so `SpecChanged` and job diffs are
  unaffected.
- It is deleted when `upsertJobVersion` evicts a version and when the job is
  purged. `job_submission` is deleted only on purge today, so it is no model
  for this. Records are included in snapshot and restore as
  `JobAdmissionSnapshot = 31`.
- The event has its own topic, `JobAdmission`, built from the Raft apply so
  every server emits the same event at the same index, and only on insert. The
  `Job` and `Evaluation` topics are unchanged. Subscribing needs `read-job`.
- Rejections are never written to Raft: anyone holding `submit-job` could
  otherwise fill every server's log and snapshots. A rejection is logged with
  the violation codes only, because a violation message is written for the
  submitter and may quote a field of the job.
- A controller's result is one of `passed`, `mutated`, `rejected`, `failed` or
  `skipped`. The requirement listed `allowed`, `rejected`, `warned`, `skipped`
  and `error`. `allowed` is split into `passed` and `mutated` because the whole
  point of the record is to say which fields a controller provided, and a reader
  should not have to compare the paths to learn whether it provided any.
  `warned` is not a result: a warning does not decide anything, and a controller
  can warn while passing, mutating or rejecting, so warnings are returned to the
  submitter and counted rather than stored as an outcome. `failed` is `error`
  under a name that matches the metric label.
- The caller of a workload identity carries the workload's own namespace as
  well as its job, allocation and task, because a workload may hold permission
  to act in a namespace other than the one it runs in and the record's own
  namespace is then not the caller's.
- One admission is logged by the server that handled it, whatever happened:
  info for an admitted write and for a re-submission that changed nothing,
  debug for a plan or a validate, info for a rejection. The line carries the
  controllers and their results, the number of fields changed and the violation
  codes — never a value, a patch or a violation message.

### Consistency and summary surfaces

- The gossip tag `wander_admission` carries the first 16 hex characters of the
  configuration fingerprint, and is absent with no controller configured.
  `serf.EventMemberUpdate`, which was ignored, is now handled so a peer's
  change is noticed. Warnings are repeated once per peer and fingerprint.
- `api.Jobs().Admission` takes `*uint64` for the version: a plain integer would
  make version 0, a job's first version, ambiguous with "the latest".
- `job inspect` keeps printing the stored job unchanged on stdout so its output
  stays machine-readable; the note goes to stderr and is left out for `-json`
  and `-t`. A 404, a 403 or an older server is ignored silently.
- The submitted source is never changed or annotated, so it can be saved and
  submitted again, which runs the controllers again. The UI shows markers on
  the stored job instead, and lists removals separately because a removed field
  has no line to mark.
- Markers cover external controllers only. Canonicalisation touches nearly
  every field and would bury the controller changes.
- A version with no submitted source — an API or Terraform submission, or one
  whose source did not survive a snapshot restore — is shown as the stored job
  already, so the notice says so and opens the marked rendering rather than
  offering to switch to something the reader is already looking at.
- A changed path the rendered job has no line for is listed beside the
  rendering. Canonicalisation or a later controller can move what an earlier one
  changed, and an unnamed list entry is addressed by a fingerprint of the
  document that controller patched; the field changed either way.

### Metrics

- Metrics are published under `wander.admission`, not the inherited `nomad`
  prefix, because nothing upstream emits them.
- A call is counted with the result of that call, not with the controller's
  standing in the record: a controller that mutates and then validates is two
  series, so `call="validate"` never reports `result="mutated"`.
- A controller excused by `failure_policy = "ignore"` is counted as a skip as
  well as a failed call, because an operator who set that policy needs to see
  how often the rules are not being applied.

### What a reader of a record or a tag may learn

These were decided in review, against the rule that whoever may read a job is
not necessarily whoever may read the agent's configuration file.

- The configuration fingerprint exists twice. The internal one covers the
  values in a controller's `env` and never leaves the server, which is what a
  reload compares. The published one, which goes into the record and the serf
  tag, covers the names of those variables and not their values: a reader who
  knows the rest of the configuration could otherwise test guesses for a secret
  against the digest offline, and there is no key two servers could share to
  prevent that. The cost is that a change to a value alone is not visible to a
  peer; the reload that restarts the controller still names it in the log.
- The record says that an ACL token asked and not which one. It is readable
  with `read-job` on its namespace, and through the event stream. The accessor
  ID and the token name go to the server log, where the request ID ties them
  back to the record. A workload's job, allocation and task stay in the record,
  because a reader who may read the record may already read that job.
- `/v1/agent/self` returns the `admission` block with every `env` value
  replaced by `<redacted>` and the names kept. Which of them is a secret is the
  operator's business and not something the agent can tell.

### Patch handling

- The members of an operation are checked before they are decoded. `encoding/json`
  matches a key without regard to case and keeps the last of a repeat, while
  json-patch reads the exact keys `op`, `path` and `from` and keeps the first,
  so an operation carrying both `path` and `PATH` would be checked against one
  and applied to the other. Anything that is not exactly one of `op`, `path`,
  `from` and `value`, and any repeat, is refused rather than ignored.
- The size of a patch is bounded before it is applied, not only afterwards. A
  `copy` whose source contains its own destination doubles the document each
  time, so a few dozen operations are enough to exhaust a server's memory
  inside the limit of 1,000. json-patch's `AccumulatedCopySizeLimit` bounds the
  growth while the patch is applied; an `add` or a `replace` can only insert
  what the patch itself carries, so bounding the patch bounds those.
- A dispatched job's payload is never sent, which the protocol already said and
  the implementation did not do: `Payload` is cleared from the copy a
  controller is given, for the existing version as well, and restored after a
  patch. It is guarded on every operation rather than only on a dispatch,
  because a `revert` registers a stored child job that carries one.
- A `user` whose supplementary groups include group 0 is refused, like a root
  uid or gid. Such a user reads and writes whatever group 0 owns, which on a
  server includes the agent's configuration and its plugin directory. It is
  refused rather than quietly dropped from the credential, because an operator
  who named that user meant something by it.
- A controller's own log lines have their field names cleaned and capped as
  well as their values. go-plugin parses a JSON line a plugin writes to stderr
  and passes the plugin's own field names on as keys, so a newline in a key
  forges a log line just as well as one in a value.

## Dependencies

- `github.com/evanphx/json-patch/v5` v5.9.11 (BSD-3-Clause) applies the RFC
  6902 patches and bounds the growth a `copy` may cause.
- The `github.com/hashicorp/go-plugin` replacement moved from
  `open-wander/go-plugin` v1.4.10-wander.1 to v1.5.2-wander.1 (MPL-2.0), which
  carries the same fix on top of the upstream release that has
  `ClientConfig.SkipHostEnv`.

Both are recorded in [the licence inventory](../licenses/README.md).

## Not implemented

Phase 2 (remote controllers over mutual TLS), a policy engine in Wander, an
HTTP transport, configuring controllers through the API, any per-job or
per-token bypass, admission for deregistration or for non-job objects, mutators
on scale and dispatch, and sending the dispatch payload to a controller.
