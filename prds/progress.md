# Norman Progress

Append-only execution log for crash recovery and reusable project patterns.

## 2026-11-08 — Dynamic host volumes imported

- Imported the approved clean-room dynamic-host-volumes PRD into
  `prds/backlog/prd-dynamic-host-volumes.md`.
- Created 31 dependency-ordered tasks across six phases in `prds/TASKS.md`.
- Recorded project commands, model strategy, verification rigor, and mandatory
  clean-room/privacy constraints in `prds/config.md`.
- Left the unrelated update, security advisory, and usage reporting PRD in
  `prds/research/`.
- Next task: 1.1, establish the public compatibility matrix and provenance
  record.

PATTERN: provenance - Post-1.6.5 public documentation and independently
observed black-box behavior may define interfaces, but never implementation.

PATTERN: privacy - Private migration evidence stays local and is translated
into synthetic acceptance cases before anything is committed or published.

PATTERN: migration - Existing directories are adopted through explicit
registration into new Wander Raft records; registration does not move, copy,
or mutate directory contents.

## 2026-11-08 — Task 1.1 complete

- Added `docs/compatibility/dynamic-host-volumes.json`, a 200-entry interface
  ledger spanning all 11 required product surfaces. Every runtime test remains
  explicitly planned and unresolved behavior remains null rather than inferred.
- Added `docs/compatibility/dynamic-host-volumes-provenance.md` with permitted
  evidence, prohibited inputs, mutable-documentation limitations, public
  contradictions, and the extension workflow.
- Added an offline validator and five unit tests with 42 mutation cases. The
  required red test first failed because the matrix was absent; later red tests
  exposed invalid PRD references and insufficient observation provenance.
- Final evidence: five contract tests passed; direct validation passed; the
  licence-boundary check passed; Deslop reported no new duplication.
- Advisor plan verdict: PROCEED. Advisor code review: PASS after both minor
  hardening findings were fixed and re-reviewed.
- The shared PRD remains in `prds/active/` because later project tasks still
  depend on it.
- Next ready tasks: 1.2 and 1.3.

PATTERN: provenance - Record operations separately from inputs, outputs,
errors, authorization, concurrency, and lifecycle; unsupported facets remain
explicitly unresolved.

PATTERN: provenance - Validate requirement references against their actual
definitions and require structured observation records rather than accepting
arbitrary anchors.

PATTERN: tooling - `git diff HEAD` excludes untracked additions, so supplement
the required scanner with no-index input until new files are tracked.

## 2026-11-09 — Task 1.2 complete

- Added a closed eight-scenario synthetic fixture catalog covering creation,
  registration, namespace separation, invalid inputs, plugin failure, and
  destructive-operation restrictions without exercising runtime behavior.
- Added a bounded offline fixture guard that reads only the registered catalog
  and public compatibility matrix, rejects unknown entries and symlinks before
  content reads, bounds file sizes, and emits only fixed diagnostic tokens.
- Added seven privacy and mutation tests. The required red test first failed
  because the fixture catalog was absent; the completed dynamic-volume suite
  passes all 12 contract and fixture tests.
- Added fixture scope and extension documentation and wired the offline checks
  into the core security workflow.
- Final evidence: fixture guard, contract validator, workflow validation,
  licence-boundary checks, whitespace checks, and Deslop passed. Independent
  review returned PASS with no findings.
- Runtime compatibility tests remain planned and unresolved matrix outcomes
  remain null. Next ready task: 1.3.

PATTERN: privacy - Admit explicit synthetic vocabulary and registered files
instead of consulting private identifier denylists; keep diagnostics independent
of rejected content.

PATTERN: compatibility - Bind fixtures to individual matrix facets and retain
null outcomes until permitted evidence resolves them.

## 2026-11-09 — Task 1.3 complete

- Added independent internal models for dynamic host volumes, capabilities,
  constraints, lifecycle labels, allocation attachments, origins, and sticky
  claims. Public API models and behavior remain deliberately separate.
- Added nil-safe deep-copy and complete equality contracts that preserve nil
  versus empty collections, nil elements, order, unknown labels, timestamps,
  and Raft indexes.
- Added tests-first typed JSON and MessagePack round trips, including integer
  values above 2^53, zero/unknown fields, collection representation, and copy
  isolation. The required red test initially failed on undefined model symbols.
- Generated codecs for the Wander-authored models and audited all existing
  generated functions for semantic stability. A temporary workspace was needed
  because the pinned retracted go-msgpack v1.1.5 generator uses a duplicate
  base64 alphabet rejected by modern Go; no repository dependency, cache source,
  or global tool was changed.
- Final evidence: focused and complete `nomad/structs` tests passed with both
  reflection and `codegen_generated` codecs; dynamic contract/privacy checks,
  licence boundary, whitespace checks, and Deslop passed. Independent review
  returned PASS with no findings.
- Validation and immutable-field rules remain task 1.4. No lifecycle operation,
  Raft state, public API, scheduler behavior, or runtime compatibility is claimed.

PATTERN: provenance - Internal representation tests establish Wander model
requirements without verifying unresolved public interface claims.

PATTERN: generation - Compare generated functions by signature and body so
relocation and formatting churn cannot conceal semantic changes.

## 2026-11-09 — Task 1.4 complete

- Added pure operation-specific validation for internal create and register
  records, capabilities, attachments, claims, capacities, constraints, and
  lexical registration paths without defaulting or mutating records.
- Added deterministic aggregated errors with stable sentinel classifications,
  safe field names, bounded mode values, and redaction of constraint contents,
  paths, identifiers, parameters, and records.
- Added an eight-field immutable identity guard covering ID, namespace, name,
  type, node assignment, origin, create index, and create time. Passing the
  guard does not authorize any other change.
- The tests-first run initially failed because the validation methods and error
  sentinels were absent. Focused and complete `nomad/structs` tests now pass in
  normal and `codegen_generated` modes, including existing static and CSI tests.
- Dynamic contract/privacy checks, licence boundary, and whitespace passed.
  Deslop findings were reviewed: transaction logic is shared, while the
  remaining typed query wrappers, schema rows, and test assertions are retained
  for type safety and clarity. Independent review returned PASS with no findings.
- Public validation envelopes, omitted-capacity defaults, update permissions,
  lifecycle rules, Raft state, API behavior, scheduler decisions, and ACLs
  remain unresolved or assigned to later tasks. Next task: 1.5.

PATTERN: validation - Preserve error classification without retaining sensitive
underlying errors or values.

PATTERN: validation - Test both prohibited identity changes and unrelated
changes outside an invariant guard's authority.

## 2026-11-09 — Task 1.5 complete

- Added namespace-scoped state-store tables for dynamic host volumes and sticky
  claims, with deterministic compound indexes for IDs, node and plugin prefixes,
  node/name uniqueness, volume references, and jobs.
- Added copy-safe transactional CRUD with create-only and exact-index CAS,
  monotonic per-table indexes, immutable identity enforcement, duplicate-batch
  rejection, claim referential integrity, and complete rollback on failure.
- Exact reads and iterators return deep copies while preserving MemDB watch
  channels. Namespace deletion now rejects namespaces containing dynamic host
  volumes without exposing volume metadata.
- The tests-first run initially failed because the state methods were undefined.
  Focused normal, race-enabled, and `codegen_generated` state tests now cover
  namespace isolation, exact and prefix scans, optional indexes, stale writes,
  failed-batch index preservation, copy isolation, watches, claims, deletion,
  and concurrent CAS.
- Dynamic contract/privacy checks, licence boundary, whitespace, and Deslop
  passed. Independent review returned PASS with no findings.
- This checkpoint establishes internal MemDB transaction behavior only. Snapshot
  serialization, restore, full blocking-query responses, FSM commands, public
  APIs, lifecycle operations, scheduling, ACLs, and runtime compatibility remain
  later tasks. Next task: 1.6.

PATTERN: state - Keep CAS, uniqueness, references, record writes, and table-index
updates in one transaction so every failure rolls back completely.

PATTERN: state - Return isolated records without discarding iterator watches;
record namespace-scoped node/name uniqueness as Wander policy, not upstream
compatibility evidence.

## 2026-11-15 — Task 1.6 complete

- Added Wander-assigned snapshot types 29 (dynamic host volumes) and 30 (sticky
  claims), persisted after namespaces with volumes before claims, each in
  `(namespace, ID)` order through the copy-returning state iterators.
- Added `DynamicHostVolumeRestore` and `DynamicHostVolumeClaimRestore`. Restore
  rejects nil and invalid records, a duplicate `(namespace, ID)`, and a node and
  name conflict, inserts copies, and returns sentinel errors only. It performs
  no namespace or claim-to-volume referential checks so a filtered restore keeps
  working. Table indexes come from the existing index snapshot entries.
- No production change was needed for blocking queries. New tests cover every
  read and list method for create, update and delete with strictly increasing
  table indexes, and correct results for unrelated namespaces and tables.
- FSM tests cover the full round trip including indexes, a pre-feature
  snapshot, failed restores that leave the old state live and not abandoned,
  the downgrade simulation with an unregistered type byte, and deterministic
  persist order without mutating live records.
- Documented the downgrade limitation in
  `docs/compatibility/dynamic-host-volumes-provenance.md`: an older binary
  refuses any snapshot that contains types 29 or 30.
- The advisor revised the task before work began: determinism means record
  order and decoded record set, not bytes, because the shared msgpack handle is
  not canonical. `helper/raftutil` was left out of scope.
- The tests-first run failed before implementation. Focused tests pass in
  normal, race-enabled and `codegen_generated` modes. Build, vet, the contract
  and fixture guards, the licence boundary, whitespace and gosec passed. Deslop
  findings were reviewed: the two persist functions and the new tests follow
  the existing per-type patterns in `fsm.go` and its tests and are retained.
- Advisor review returned MINOR. Improvement notes: the persist isolation test
  cannot observe aliasing because state reads already return copies; the copy
  and index guards in restore are caught by the state-level tests, not the FSM
  tests. Phase 1 is complete and collapsed into `TASKS-archive.md`. Next
  unblocked tasks: 2.1 and 3.1.

PATTERN: snapshot - Wander snapshot type bytes are append-only below the
reserved 64+ range; an older binary refuses the whole snapshot on an unknown
type, so every new type is a downgrade barrier that must be documented.

PATTERN: restore - Check duplicates and unique keys explicitly because a MemDB
insert replaces silently; keep cross-table checks out of restore so filtered
restores still work.

PATTERN: testing - Assert snapshot determinism on record order and decoded
content, not bytes; simulate an older binary with an unregistered type byte.

## 2026-11-15 — Task 3.1 complete

- Added the namespace capabilities `host-volume-create`, `host-volume-register`,
  `host-volume-read`, `host-volume-write` and `host-volume-delete` to the ACL
  policy parser. The compiled ACL needed no change: the existing namespace
  evaluation already handles exact, glob and wildcard namespaces, deny
  precedence and management tokens.
- The capabilities are independent, and the `read`, `write` and `scale`
  namespace shorthands grant none of them. This is recorded as Wander policy
  because the ACL-surface assertions DHV-B-137 to DHV-B-144 are unresolved. An
  operator with `policy = "write"` must list the capabilities explicitly.
  Revisit when the evidence resolves the shorthands.
- The "X or host-volume-write" alternatives in the API evidence are
  endpoint-level checks for phase 4, not implications in the policy compiler.
- Mixed-version note recorded: a server without this change rejects a policy
  that contains a `host-volume-*` capability, so such policies are applied only
  after every server is upgraded.
- The tests-first run failed to compile on the undefined constants. The parser
  test and the table-driven matrix pass in normal and race-enabled modes.
  Build, vet, contract and fixture guards, licence boundary and whitespace
  passed. Advisor review returned PASS.
- Ran in parallel with task 2.1 in a separate worktree. The harness created
  the worktrees from `main`, not from the feature branch.

PATTERN: acl - When evidence does not resolve a shorthand or implication, keep
capabilities independent and deny by default, and record the choice as Wander
policy with its operator-visible consequence.

PATTERN: tooling - Workflow worktrees start from `main`; tell workers to
fast-forward to the feature branch first, or export the diff against the
worktree's own base.

## 2026-11-15 — Task 2.1 complete

- Added the client settings `host_volume_plugin_dir` and `host_volumes_dir`
  (names and default suffixes from evidence DHV-B-074 and DHV-B-075) to the
  agent configuration, with merging, and carried the resolved values into
  `client/config.Config`. Defaults are `data_dir/host_volume_plugins` and
  `data_dir/host_volumes`, derived in `convertClientConfig` only.
- Validation is pure and touches no filesystem: a relative path is rejected and
  names the key, and identical explicit plugin and volume directories are
  rejected as Wander policy.
- Added `Config.StaticHostVolume` as the lookup seam for static and dynamic name
  collisions. DHV-B-078 is unresolved, so no contract wording was added.
- The criterion "empty explicitly required paths" was resolved against the
  evidence: an empty value means use the default, so it is not an error.
- A change to either directory needs an agent restart, because the client
  reload path applies only TLS and fingerprinting. Recorded in field comments.
- The tests-first run failed before implementation. Advisor review rejected the
  first attempt (missing licence headers on new test files, a displaced doc
  comment, and no test through `IsValidConfig`); the fix round passed with
  MINOR notes. Focused tests pass in normal and race-enabled modes. Build, vet,
  contract and fixture guards, licence boundary and whitespace passed.
- The orchestrator dropped the worker's addition to
  `website/content/docs/configuration/client.mdx`: that tree is inherited,
  unpublished and under provenance review. Operator documentation for these
  settings is still owed, in Wander's own docs.
- Open items for 2.2 and 2.3: with no data_dir and no explicit value both
  resolved directories are empty and must be treated as "dynamic host volumes
  unavailable"; the equal-directory check compares explicit values only, so
  check the resolved values too; directories are not created yet.

PATTERN: config - Keep operator-written values in the agent config and derive
defaults only in the converted client config, so merge and reload comparisons
stay clean.

PATTERN: docs - Do not add new material to the inherited `website/` tree; write
operator documentation in Wander's own docs.

## 2026-11-15 — Task 2.2 complete

- Added `client/hostvolume`: discovery of regular executable files directly in
  the plugin directory (no recursion, symlinks and other non-regular entries
  skipped, sorted by ID, capped at 32) and a bounded runner. The runner uses an
  explicit argv with no shell, an environment of `DHV_OPERATION=fingerprint`
  plus a fixed PATH, a 5 second timeout, 1024-byte caps on stdout and stderr,
  and a process-group kill on Unix.
- Added the periodic `plugins_host_volume` client fingerprinter. Healthy
  plugins are advertised as node attributes
  `plugins.host_volume.version.<id>`. `structs.Node` is unchanged, so an older
  server ignores the new data and no codecs were regenerated.
- `convertClientConfig` now rejects resolved plugin and volume directories that
  are equal. The check is lexical.
- The built-in `mkdir` plugin is not advertised and the ID is reserved; that is
  task 2.4. No external plugins are discovered on Windows.
- Wander policy recorded in the provenance document for every point the
  evidence leaves open: node representation, ID and version rules, exit
  status, output limits, environment and working directory.
- OPEN, must be settled before task 2.3: the fingerprint stdout encoding is
  unresolved in the evidence (DHV-B-080 only says the version comes back on
  stdout). The implementation accepts one plain version line. If the public
  plugin specification defines a structured format, existing plugins will be
  reported unhealthy. Record the public evidence and adjust the parser.
- The tests-first run failed before implementation. Advisor review returned
  MINOR. The orchestrator added a test that a timeout kills the plugin's child
  processes (confirmed by mutation: it fails without the group kill) and
  lowered the expected unsupported-platform diagnostic to debug level.
- Improvement notes: the first fingerprint pass runs synchronously during
  client start under the node lock, so slow plugins can delay start by up to
  40 seconds; the inherited fingerprint manager never re-runs a periodic
  fingerprinter after one error, so this fingerprinter never returns one.
  gosec reports G204 for the plugin exec, which is inherent to running a
  plugin from the configured directory.
- Focused tests pass in normal and race-enabled modes. Build, Windows compile,
  vet, contract and fixture guards, licence boundary and whitespace passed.

PATTERN: exec - Run plugins with an explicit argv and environment, bounded
output writers, a deadline, and a process-group kill; test the group kill by
checking that a child process is gone.

PATTERN: fingerprint - A periodic fingerprinter must not return an error for
expected faults, and should clear stale attributes by scanning the node's
current attributes so it is correct after a restart.

## 2026-11-15 — Corrections to tasks 3.1 and 2.2 from public documentation

- The project owner authorised reading the public documentation to settle two
  points the evidence file left unresolved. Read on 2026-11-15: the plugin
  authoring specification (`SRC-plugin`), the API volumes page (`SRC-api`) and
  the ACL policy specification (new source `SRC-acl-spec`). The evidence cutoff
  moved to 2026-11-15 and the validator allow-list gained the ACL policy
  specification path. Only interface facts were recorded; example plugin code
  on the page was not read into the record.
- Task 3.1 corrected: `host-volume-write` grants all five capabilities,
  `host-volume-register` grants create and read, `host-volume-create` grants
  read, the `read` shorthand includes `host-volume-read` and the `write`
  shorthand includes `host-volume-write`. The earlier independent,
  deny-by-default model would have stopped tokens with `policy = "write"` from
  managing volumes.
- Task 2.2 corrected: fingerprint stdout is one JSON object with a string
  `version` that go-version accepts. A plain version line is now rejected.
  Added reason code `invalid_output`.
- Recorded for task 2.3 in DHV-B-081, 082 and 096 to 102: the create and delete
  environment variables, the create output (`path`, `bytes`), the discarded
  delete output, the optional `error` object, 60 second timeouts, idempotency,
  per-name concurrency safety, no automatic retries, and cleanup rules.
- A validator test assumed the first source's date equals the evidence cutoff;
  it now uses the source's own date.
- Tests were changed first and failed before each fix. ACL, plugin, fingerprint
  and dependent server tests pass, with race detection where applicable.

PATTERN: provenance - When the evidence file leaves a public interface point
unresolved, stop and resolve it from the permitted public documentation before
implementing, instead of choosing a narrower Wander policy. A deny-by-default
or stricter-format guess breaks compatibility as surely as a wrong one.

## 2026-11-15 — Task 2.3 blocked on evidence

- The advisor returned REVISE and the worker reported BLOCKED before writing
  code: five plugin-compatibility points were not settled by the evidence.
- The public plugin specification was re-read with those questions. Settled
  and recorded: capacity variables are byte counts; `DHV_PARAMETERS` is the
  parameters as JSON text; the create example shows `bytes` as a number and
  `path` may lie within `DHV_VOLUMES_DIR` or elsewhere; the optional `error`
  object applies to create and delete and its message is returned to the user;
  a failed create exits non-zero; the plugin runs as the agent's user.
- Not stated by the documentation, so still open: the value of the capacity
  variables when capacity is unset; the value of `DHV_PARAMETERS` when there
  are no parameters; whether a variable with an empty value is set to an empty
  string or omitted; whether `bytes` or `path` may be omitted; whether the
  `error` object counts on a zero exit.
- These need either a black-box observation with a synthetic plugin on an
  official binary, or an owner decision to accept a tolerant Wander policy.
- Task-text corrections to apply when 2.3 resumes: the orchestrator, not the
  worker, updates `prds/`; delete stdout overflow truncates and does not kill
  the plugin; create needs a larger stdout limit than fingerprint; the 60
  second deadline starts after the per-volume lock is acquired.

## 2026-11-17 — Task 2.3 complete

- The owner chose to proceed with a tolerant policy for the five points the
  public specification does not state, and to verify them later by black-box
  observation on an official binary. An observation kit (synthetic recording
  plugin, two volume specifications, record template) was handed to the owner;
  it is not committed.
- Added `Ops.Create` and `Ops.Delete` in `client/hostvolume/operation.go`. The
  environment is an explicit allowlist of the documented variables plus the
  fixed PATH. The deadline is 60 seconds and starts after the per-volume lock
  is held; waiting for the lock honours the caller's context. The lock is a
  reference-counted semaphore whose entries are removed when unused.
- The five pending points each sit in one small function: `formatCapacity`
  (unset is 0), `encodeParameters` (none is `{}`), `buildEnv` (every variable
  always set, empty as an empty string), `parseCreateOutput` (path required,
  bytes optional), `parsePluginError` (read only on a non-zero exit).
- Create results are validated: the path must be absolute, clean, bounded, free
  of control characters and not the root. It need not lie under the volumes
  directory. Returned bytes are not checked against the requested capacity.
- Delete stdout is truncated and discarded, so a chatty plugin is not killed.
- Parameter values are redacted from every surfaced message before
  truncation. A very short value is redacted wherever it appears.
- `plugin.go` changed additively only; the fingerprint path is unchanged.
- The tests-first run failed before implementation. Advisor review returned
  MINOR. The orchestrator tightened the redaction test so that it fails when
  truncation runs before redaction (confirmed by mutation). The worker's
  mutation checks covered the lock, the path clean check, the environment
  allowlist and redaction.
- Tests pass in normal and race-enabled modes (repeated runs). Build, Windows
  compile, vet, guards, licence boundary and whitespace passed.
- Follow-up: when the observation arrives, record it as a black-box source,
  update DHV-B-081, 092 to 094 and 096, and adjust the five functions.

PATTERN: redaction - Redact sensitive values before truncating, and test with
a value that straddles the cut so a surviving prefix is detected.

PATTERN: locking - Start an operation deadline only after the per-key lock is
held, bound the wait by the caller's context, and remove unused lock entries.

## 2026-11-17 — Task 2.4 complete

- The public volume specification was read for the built-in plugin before the
  task started and recorded in DHV-B-103 to DHV-B-106: plugin id `mkdir`, a
  directory in `host_volumes_dir` named after the volume ID, `mode` (string,
  default 0700), `uid` and `gid` (integers, default the agent's user, ignored
  on Windows), capacity ignored. Delete behaviour and unknown parameters are
  not stated.
- Added `Ops.CreateBuiltin` and `Ops.DeleteBuiltin`, sharing the per-volume
  lock with external operations. Delete takes no path: it derives the
  directory from the volume ID, so it cannot be aimed at a registered
  external directory.
- Confinement: the volume ID must match `[a-z0-9_-]{1,64}`; the root's final
  element must not be a symlink; the root is opened once and the volume
  directory is opened without following symlinks, with same-file checks;
  ownership and mode are applied on the open descriptor, never by path.
- Wander policy, recorded in the provenance document and still to be confirmed
  by the owner: delete removes the directory and its contents and succeeds
  when it is gone; create is idempotent; bytes is always 0; unknown parameters
  are ignored; setuid, setgid and sticky bits are rejected; no uid or gid
  lookup is made; a missing managed root is created with mode 0711; the
  advertised version is 1.0.0; the plugin is disabled on Windows.
- The fingerprinter advertises `plugins.host_volume.version.mkdir` when the
  volumes directory is set, and now clears stale attributes whenever the node
  is known.
- The tests-first run failed before implementation. Advisor review returned
  MINOR. The orchestrator made the dangling-symlink case assert its reason
  code, added a regular-file case, and marked two tests as not parallel.
- Mutation checks by the worker turned the intended tests red for ID
  validation, the root check, uid range, special mode bits and chown failure
  handling. Removing a single symlink guard stays green because the guards
  overlap; that redundancy is deliberate.
- gosec reports G301 for the 0711 managed root. Other users need search
  permission on the root to reach a volume directory they own.
- Tests pass in normal and race-enabled modes. Build, Windows compile, vet,
  guards, licence boundary and whitespace passed.

PATTERN: confinement - Validate the untrusted name as one safe path element,
open the root once, open children without following symlinks, and change
mode and owner on the open descriptor; derive delete targets, never accept
them.

## 2026-11-19 — Phase 1 merged; sweep of Phase 1

- Phase 1 merged to `main` as `775094619e` (PR #59). `feat/dhv-phase-2` was
  rebased onto `main`.
- Comments: no change. The Phase 1 Go files hold 43 comment lines against
  1,785 lines of code, the longest block is three lines, and no task, phase or
  requirement numbers remain in comments.
- Invariants: 71 guards were broken one at a time, Go through `go test
  -overlay` and Python in a throwaway checkout. 61 are caught by an existing
  test. 10 survived, and two independent verifiers confirmed all 10 with an
  input that the unmodified code rejects and the broken code accepts. None was
  refuted. These are gaps in test coverage, not defects: the code is correct
  today.
- State store (`nomad/state`), none reachable yet because only tests call
  these functions:
  - `DynamicHostVolumeClaimsByNamespace` can return every namespace's claims
    and no test notices. No test stores a claim outside `default`, so the
    other claim listers are probably in the same position. Medium.
  - `UpsertDynamicHostVolumes` can accept a type other than `host` and no test
    notices. Restore rejects such a record, so one stored record would make
    every later snapshot fail to restore. Medium.
  - `UpsertDynamicHostVolumeClaims` can skip `Validate` and no test notices.
    Only an empty `TaskGroupName` becomes storable; the other five fields are
    still rejected, three of them with a different error code. Same snapshot
    cost. Low.
- Evidence ledger validator (`ci/validate_dynamic_host_volume_contract.py`):
  - A source with a prohibited category passes when its locator is the
    provenance record. The eight "prohibited category" test cases are rejected
    by a different rule. High.
  - A local source can point at any file that contains the anchor. Medium.
  - A behaviour can be marked implemented or verified while citing planned
    tests. Medium.
  - A test can be marked implemented against a function that does not exist.
    The existing case fails the name pattern first. Medium.
- Fixture guard (`ci/check_dynamic_host_volume_fixtures.py`):
  - A fixture can state an invented expected status or value on a resolved
    case. High.
  - A repeated JSON key lets a shadowed first value go unchecked, including
    `synthetic_only: false`. The contract validator does not check for
    repeated keys at all. High.
  - The catch-all error branch can print exception text. Only type and key
    names leak today. Low.
- Shared cause for five of the ten: the tests assert that some error is
  raised, not which rule raised it, so a case rejected by a different rule
  still passes.
- No tests were added. Which gaps are worth a test is the owner's decision.

PATTERN: testing - A negative test that asserts only "an error was returned"
keeps passing when a different rule rejects the input. Assert the specific
error or rule, and give each guard one input that is valid in every other
respect.

## 2026-11-19 — Task 2.5 complete

- Owner decision: a client reports each ready dynamic volume in the node's
  existing `HostVolumes` map (option A), so the inherited scheduler check
  keeps jobs off a node where the volume is unavailable. No new RPC and no
  new top-level node field.
- Added `client/hostvolume/manager.go`, the only writer of client volume
  records, with a record type in `client/hostvolume/state` and three new
  methods on the client state store (bucket `hostvolumes`, no state version
  change). The manager restores records at start, reconciles them every 30
  seconds and publishes the ready set only when it changes. The client runs
  restore and the periodic loop in its shutdown group.
- `ClientHostVolumeConfig` gained `ID`, set to the volume ID for a dynamic
  volume and empty for a static one. An agent `host_volume` block cannot set
  it. Without a marker the scheduler could not tell a dynamic volume from a
  static one and so could not enforce its namespace.
- Wander policy, recorded in the provenance document and still to be
  confirmed by the owner: names are unique per node and a static volume wins
  a conflict; between dynamic volumes the lower volume ID wins; a record for
  another node is never reported; a registered path is only stat-checked;
  restore re-runs the plugin's create once; a create that returns another
  path is not retried until the next client start; a plugin-created volume
  whose directory disappeared is created again, empty, on the next pass;
  restore runs in the background with a five minute bound; the manager's
  delete applies only to plugin-created volumes.
- First run reported BLOCKED before writing code: regenerating
  `structs.generated.go` reordered about 3,300 lines. Two causes: the
  generator's input order came from `ls` and so depended on the locale, and
  the pinned go-msgpack 1.1.5 generator panics on current Go. With a C locale
  and a patched temporary copy of the module, the unmodified tree regenerates
  byte for byte and the new field changes 75 added and 26 removed lines, all
  in the `ClientHostVolumeConfig` functions. PR #63 puts that fix into
  `make generate-structs`, together with a bump of the pinned `stringer`,
  which also crashed.
- The tests-first run failed before implementation. Advisor review returned
  MINOR. The orchestrator then:
  - made the store load happen once, before restore or the first entry point
    call, so a volume created before the background restore finishes is not
    replaced by a later read of the store, and restored only records read
    from the store;
  - stopped periodic retries of a `path_changed` volume, because each retry
    is another create;
  - added tests for the request restore passes to create, a plugin installed
    after start, a logged unreadable record, the `path_changed` rule and a
    create that runs before restore;
  - raised the timeout of two process-kill tests from 500 ms to 3 s. They
    read a PID file the plugin writes, and on a loaded machine the plugin was
    killed before it wrote it.
- Known limits: the diagnostic for an unavailable volume stays on the client
  (logs and the manager); the server only sees that the volume is absent from
  the node. No client-level test asserts that the host volume goroutine stops
  on shutdown; the manager-level test covers the loop.
- Build, Windows compile, vet, focused tests in normal, race-enabled and
  `codegen_generated` modes, both guards, the licence boundary and whitespace
  checks passed. gosec reports only the findings accepted earlier.

## 2026-11-19 — Follow-ups opened outside the task list

- PR #62 adds a test for each of the ten gaps the Phase 1 sweep confirmed.
  Each test fails when its guard is removed.
- PR #63 fixes `make generate-structs` on current Go.

PATTERN: generation - Run the codec generator with `LC_ALL=C`; its output
order follows the order of the input files. Require a byte-identical
regeneration of the unmodified tree before trusting a diff.

PATTERN: concurrency - When restore runs in the background, load persisted
state once before any entry point can write, and mark which records came from
the store so the restore pass does not repeat work done in the same run.

PATTERN: testing - A test that reads a file its child process writes must
give the child time to start on a loaded machine; a short operation timeout
turns it into a flaky test.

## 2026-11-19 — Owner decisions

- The owner accepted the Wander policy choices of task 2.4 (built-in mkdir
  plugin) and task 2.5 (restart reconciliation) as recorded in the provenance
  document.
- The black-box observation of plugin inputs (five points from task 2.3) is
  deferred until the owner can run it. The orchestrator does not run an
  official Nomad binary itself without the owner's explicit approval.
- PR #62 (sweep gap tests) and PR #63 (`make generate-structs`) merged to
  `main`.

## 2026-11-19 — Task 2.6 complete

- Added the client RPC endpoint `HostVolume.Register` in
  `client/host_volume_endpoint.go`, with request and response types in
  `client/structs/host_volume.go` (outside the code generator's input, so no
  generated file changed). It is for servers only, adds no HTTP route and
  performs no ACL check. Nothing on the server calls it yet.
- `Manager.AddRegistered` now validates the request before taking the volume
  lock and applies the repeat rules: an identical repeat returns the current
  status and writes nothing; a repeat that differs in namespace, name or path
  is rejected; an ID that belongs to a plugin-created volume is rejected.
- Advisor verdict was REVISE, because a typed error does not survive the RPC
  transport. Adopted as Wander policy: a classified rejection returns no RPC
  error and carries a reason code and message in the response; only internal
  failures return an RPC error. The reason-code table and the check order are
  in the provenance document. The owner accepted this policy on 2026-11-20.
- Registration never runs a plugin and only calls `os.Stat` on the path. A
  regular file is accepted, as for static host volumes.
- The tests-first run failed before implementation. Advisor review returned
  MINOR. The orchestrator added a check to every rejection case that no plugin
  was invoked and corrected the reason-code table for a malformed node ID.
- Not covered at endpoint level, only at manager level: the persisted record,
  restart, and the plugin-volume-ID rejection.
- Build, Windows compile, the `codegen_generated` build, vet, focused tests in
  normal and race-enabled modes, both guards, the licence boundary and
  whitespace checks passed. gosec reports only the findings accepted earlier.

PATTERN: rpc - An error returned from a client RPC reaches the caller as text
only. Carry a rejection the caller must classify in the response, and keep
the RPC error for failures of the call itself.

## 2026-11-20 — Phase 2 merged; sweep of Phase 2

- Phase 2 merged to `main` as `ce8b08584b` (PR #66). CI found three things
  the local checks had not covered: the repository's Semgrep rule for loop
  variables in goroutines, the rule that every package with tests is in a CI
  test group, and `hclfmt` formatting of a test configuration file. Semgrep
  and the steps of `make check` are now run locally before a pull request.
- Comments: the 26 new Go files hold 588 comment lines against 5,278 lines of
  code (ratio 0.11). Two comments and five passages of the provenance record
  still described the work as pending ("a later task", "nothing calls it
  yet") and were rewritten to state the current facts. The one block over ten
  lines, on `Manager.AddRegistered`, was left alone: it is the check order and
  the repeat rules, and every sentence is a separate promise.
- Invariants: four agents listed 94 guards with an exact one-edit break each;
  the orchestrator ran the breaks one at a time through `go test -overlay`.
  71 are caught by an existing test. 23 survived their whole package and went
  to three verifiers told to refute them: 21 are confirmed gaps, 1 is
  confirmed but cannot be tested without a new test seam, and 1 was refuted
  (a second guard still stops it).
- A defect, found while reading the manager and confirmed on unmodified code:
  records loaded at start keep the status the previous run stored, and the
  create, register and delete entry points publish the ready set. A call that
  arrives before the background restore has re-checked the records publishes
  volumes whose path is gone or whose plugin has not been asked again. Restore
  corrects it when it finishes, which can take up to five minutes. No server
  calls the client yet, so it cannot happen today. Suggested fix: publish a
  record only after it was created or checked in the current run.
- Confirmed gaps, plugin execution and configuration:
  - the five second fingerprint default is never exercised; every test sets
    its own timeout. This path is live: a hung plugin holds the node lock at
    client start for as long as the default says. High.
  - redaction replaces the longest parameter value first; no test has one
    value inside another, and with the order reversed most of the longer
    value leaks. High.
  - the sixty second operation default is never exercised. Medium.
  - the one second wait after a kill is never exercised by a helper that
    leaves the process group while holding the output pipes. Medium.
  - an unclean plugin directory equal to the derived volumes directory is not
    tested. Low.
- Confirmed gaps, volume manager, store and endpoint:
  - a repeated create whose store write fails could run the plugin's delete
    on a live volume. High impact, low likelihood.
  - at the restore deadline, records the pass never reached keep the stored
    status. Medium.
  - a result computed before a re-create can overwrite the new record.
    Medium.
  - a pass waiting on a delete could re-create the deleted volume; the
    existing test uses a ready record created in the same run, which neither
    create branch would touch. Medium.
  - a changed path or owner under an already published name is not
    republished. Medium.
  - a cancelled lock wait in the register endpoint could be answered as a
    final rejection. Low to medium.
  - a record of another node could be published in the window of the defect
    above; it becomes an equivalent mutant once the defect is fixed. Low.
  - a name-conflicted plugin volume is created again on every pass. Low.
  - a stored record under another key is returned. Low.
- Confirmed gaps, built-in mkdir plugin:
  - a relative symlink inside the managed root is followed when both the
    directory check and the same-file check are removed; the existing symlink
    cases use absolute targets, which `os.Root` refuses by itself. Medium.
  - a failed chmod is not tested; only chown is. Medium.
  - a failed removal on delete is not tested. Medium.
  - an inspection error on the managed root is not tested; delete would
    report success. Medium.
  - an inspection error on the volume directory is not tested; only a macOS
    ACL reaches it without a new seam. Low.
  - create and delete holding the volume lock for their whole duration is not
    tested at the `Ops` level. The manager's own lock masks both today. Low.
- Confirmed, not testable today: without `O_DIRECTORY` a FIFO swapped in at
  the volume name blocks create while it holds the volume lock. Reaching it
  needs a hook between the inspection and the open. Low.
- Refuted: removing only the plain-directory check at the volume name; the
  open flags, `os.Root` and the same-file check still reject every
  non-directory.
- Unit tests run as root in CI, so tests that rely on permission bits protect
  local runs only unless a seam is added.
- Unrelated to the sweep: `wander executor` and `logmon` processes from
  `TestE2E` runs on 2026-11-14 are still running on the development machine.
- No tests were added and the defect was not fixed. Both wait for the owner.

PATTERN: sweep - Let agents write the breaks as exact one-edit entries that
only have to compile, then run them from one place, one at a time; concurrent
test runs on a package with timing-sensitive tests would turn noise into
verdicts.

PATTERN: testing - A default that every test overrides is untested. Exercise
the zero value at least once, or assert the default through a small function.

PATTERN: state - A status restored from disk is a claim from the previous
run. Do not act on it, or publish it, until the current run has checked it.

## 2026-11-21 — Phase 2 sweep follow-up: defect fixed, gaps tested

- Owner decision: fix the early publish defect and add a test for every
  confirmed gap.
- Defect. An entry keeps a `checked` flag, set when this run creates the
  record or a pass evaluates it, and only checked records are published. The
  new test fails on the code before the fix: a registered volume whose path
  was gone was published by a create, register or delete call that ran before
  restore.
- 20 of the 21 gaps have a test that fails when the guard is removed. The
  21st, a record of another node published before restore, is closed by the
  fix: such a record is never published now, and the node check in the set
  builder became a second defence.
- The case recorded as not testable (a FIFO swapped in at the volume name) is
  tested as well, through the inspection hook added for the other mkdir cases.
- Test hooks in the built-in plugin: `applyMode`, `inspectVolume` and
  `removeTree`, beside the existing `applyOwner`. Unit tests run as root in
  CI, so a permission failure cannot be arranged through the filesystem.
- The operation time limit moved into `Ops.timeout(op)`, so the 60 second
  default of create and of delete is asserted without waiting for it. The
  5 second fingerprint default is exercised for real, which adds 5 seconds to
  the package's tests.
- Correction to the entry above. It reported 94 breaks. A further 12 had been
  written for the manager and the record type and were only compiled, never
  run. They are run now: 8 were caught and 4 were not. The 4 have tests too: a
  plugin create over a registered volume's ID, a restore cancelled by
  shutdown, a quiet pass that must not write to the store, and the length
  bound of a reason code.
- Final run: 110 breaks (the 106 above, one more for the delete default and
  three for the fix). 108 fail a test. The other two are the refuted break
  and the node check that the fix made redundant.
- The same three gosec findings as on `main` (running a plugin, the 0711
  managed root, an unchecked close on an error path); none is new.

PATTERN: sweep - Count the breaks that ran, not the ones written. A list that
was only compiled reports nothing.

PATTERN: testing - A hook that replaces one filesystem step can also act
between two steps, which makes a race window testable without a race.

## 2026-11-20 — Task 3.2 complete

- Added `selectDynamicHostVolumeNode` in `nomad/dynamic_host_volume_node_selection.go`.
  It reads a state snapshot and a volume and returns the node, a rejection
  (`node_not_found`, `node_pool_mismatch`) or a diagnostic with per-reason
  counts. Nothing calls it yet; the create API is task 4.2.
- Rules, each node counted under the first it fails: node pool, readiness,
  scheduling eligibility, drain, plugin health, constraints, name conflict.
  Constraints reuse the scheduler's checker through a per-call context; its
  metrics are never exposed because they hold constraint text.
- Name conflicts scan every dynamic volume record, in any namespace and
  state, plus the node's host volumes. The existing index is keyed by
  namespace first and cannot answer the question.
- Wander policy, recorded in the provenance record: the node pool `all` and an
  empty pool mean every pool; among eligible nodes the one with the fewest
  dynamic volume records wins, then the lowest node ID.
- The advisor corrected the task text: the plugin attribute is
  `plugins.host_volume.version.<plugin id>`, not the reversed form the
  orchestrator wrote. Review returned MINOR; the orchestrator made the leak
  check effective, documented that selection is for creation only, and noted
  that the node ID comparison is a guard against a change of iteration order.
- Twelve one-edit breaks of the rules each fail a test. Build, Windows
  compile, vet, race tests, golangci-lint, Semgrep, gosec, the guards, the
  licence boundary and the test group check passed.

PATTERN: orchestration - Copy an identifier from the code into a task, not from
memory. The advisor caught a reversed attribute name that would have matched
no node.

## 2026-11-20 — Black-box observation of plugin inputs

- Observed five points the specification does not state, against a public
  release binary on a private local agent. The record is in the provenance
  document under `#observation-plugin-inputs`, and the ledger cites it as
  `SRC-observe-plugin-inputs`.
- Three points matched Wander. `DHV_PARAMETERS` for a volume without
  parameters changed from `{}` to `null` to match.
- Kept as known differences: Wander rejects an error object returned with exit
  status 0, runs plugins with a fixed `PATH`, and uses the plugin directory as
  the working directory.

## 2026-11-21 — Task 3.3 complete

- `VolumeRequest.Validate` accepts `file-system` and the two single-node
  access modes on a host volume request. Reader-only requires `read_only`.
  `VolumeRequest.HostVolumeModes` applies the documented defaults.
- `HostVolumeChecker` treats a node entry with a volume ID as dynamic. The
  record must be in the job namespace, belong to the candidate node, carry the
  requested name, be ready and list a capability equal to the effective modes
  of every request. A static volume keeps its rules and cannot serve a request
  that names a mode.
- Three bounded filter reasons name the requested source only.
- The checker stays among the per-node checkers: host volumes are not part of
  the computed node class. A test with two nodes of one class covers both
  stacks.
- Not covered here: writer conflicts and plan-apply checks (3.4). A volume
  that becomes ready through a server-side change alone, with no node update,
  does not unblock a blocked evaluation; the client fingerprint update does.
- Review returned MINOR. The worker wrote tests with the implementation, not
  before it; the advisor confirmed with build overlays that removing the
  namespace wiring, the node comparison, the ready check or the per-node
  placement each fails a test.

PATTERN: orchestration - Ask the worker to report the failing test run before
the implementation, or the tests-first rule cannot be checked afterwards.

## 2026-11-21 — Task 3.4 complete

- Public documentation lists four access modes; Wander had two. Added
  `single-node-single-writer` and `single-node-multi-writer` (owner decision).
- A second observation (`#observation-scheduling`, `SRC-observe-scheduling`)
  settled the writer rules. `single-node-writer` does not limit writers; only
  `single-node-single-writer` does. The PRD line that said otherwise is
  corrected.
- Changed from task 3.3 to match the observation: a static host volume ignores
  modes on the request, and a `read_only` request is refused on a
  `single-node-writer` capability.
- Writer accounting is derived from the node's proposed allocations. No Raft
  state was added and `Attachments` stays unused. One pure function in
  `nomad/structs` is called by the scheduler checker and by the plan applier,
  which also re-checks the record for each new placement.
- Wander policy where the evidence stops: a user through another mode
  conflicts with a single-writer holder when either is read/write.
- Consequences to keep in mind: a canary writer next to a running
  single-writer holder on the same node cannot be placed. With node plan
  rejection tracking enabled (off by default), repeated writer conflicts count
  against the node; consider excluding them in 6.1.
- Upgrade note for 6.4: an older server rejects volume records with the two
  new modes and does not apply the read-only rule for `single-node-writer`.
- `TestPlanApply_applyPlanWithNormalizedAllocs` fails intermittently on `main`
  as well (6 of 25 runs without this change). Not caused by this work.
- Review returned PASS for the modes and MINOR for the accounting; the
  orchestrator made plan allocations in two tests carry no job, renamed one
  case, and added a case for an updated holder beside a new placement.

PATTERN: evidence - Read the public documentation for a field again before
implementing the task that enforces it. The model from an earlier phase had
two of four access modes.

PATTERN: observation - Wait for an allocation line or a placement failure, not
for the word "running", which also appears in the deployment status.

## 2026-11-21 — Task 3.5 complete

- The task volume hook read the host volumes captured when the task runner
  was built, so it missed volumes published later and, after an agent restart,
  ran before the dynamic volumes were restored. It now reads the current set
  through a function the client injects (same route as the cpuset path
  getter); a nil function keeps the old behaviour.
- Restart ordering uses a bounded wait on `Manager.Restored()`, only when a
  requested source is missing. A recoverable prestart error was rejected:
  prestart also runs for restored running tasks, and an exhausted restart
  policy would kill them.
- The client offers a dynamic volume only to allocations of the record's
  namespace (`Manager.Namespace`); anything else is `missing <source>`.
- The missing-volume error log no longer prints the host volume set, which
  held paths. It logs the missing sources and a count.
- Release point pinned with tests in the scheduler, the plan applier and the
  FSM: a holder releases the volume when its client reports it complete,
  failed or lost; a holder stopped by the server but still running keeps it.
  No production change was needed on the server.
- Open gaps recorded in the provenance document (`#writer-accounting`), for
  6.1: a plan that stops a holder and places an unlinked writer (another task
  group on the same source, a system job) can start the new writer while the
  old one still runs; a holder reported lost does not wake a blocked
  evaluation by itself.
- A static volume name that is not configured now fails after the first
  restore ends when the agent has just started, with the same message.
- The ledger JSON is unchanged: no new public evidence was gathered. The
  policy is in `#task-mounts`.
- Review returned MINOR; the orchestrator stopped one test from changing the
  node's map in place and corrected a test comment.
- The Semgrep rules report the same 45 findings on the changed files on
  `main` (existing `time.After` uses in `client.go` and `task_runner.go`).

PATTERN: client - Hooks must not read state through the config pointer
captured at construction when that state changes at run time; inject a
function.

## 2026-11-21 — Task 3.6 complete

- Public documentation gives the `sticky` field and the claim endpoints but
  not when claims are created or removed, nor what happens when the claimed
  volume cannot be used. A two-node observation (`#observation-sticky`,
  `SRC-observe-sticky`) settled it. The first two runs were lost to harness
  faults (no advertise address on the second agent, a reschedule delay below
  the minimum, a wrong status column).
- The rule is an inference that fits every observed case: with a free claim
  (volume exists, not used by a live allocation of the group) only that
  volume is feasible; with none, any compatible volume, and a claim is
  created.
- 3.6a added the field (validation, diff, conversion, codec). 3.6b added one
  pure rule in `nomad/structs` used by the scheduler checker and the plan
  applier, and claim creation through a new field on the plan result request,
  written in the same transaction as the allocations. No new Raft message or
  snapshot type.
- Wander policy: live for this rule excludes server-stopped allocations; a
  claim keeps its first allocation; skipped claims do not fail the plan.
- Open, for later tasks: claim removal on purge and garbage collection (3.7);
  the partial-plan and plan-rejection-tracking gaps (6.1); mixed-version
  servers drop claims silently (6.4 upgrade note).
- Owner decision (2026-11-21): deleting a volume that no allocation uses
  also deletes the volume's claims. The observed binary keeps the stale
  claim; Wander will not. Today the state store still refuses the delete
  while a claim exists; change it with the delete path (3.7 or 4.3).
- Reviews returned MINOR for both halves; the orchestrator corrected two test
  comments, renamed a helper and removed a dead branch.

PATTERN: observation - Check that the harness really performed each action
(an allocation label that changes, an exit code) before reading results.

PATTERN: codegen - Regenerating `structs.generated.go` can bring in codecs
that an earlier change left stale; check the hunks and say so in the commit.

## 2026-11-22 — Task 3.7 complete

- A second two-node observation (`#observation-node-down`,
  `SRC-observe-node-down`) covered what the first left open. A down node
  keeps its volume records, still listed as ready; jobs wait and do not move,
  sticky or not; a garbage-collected node keeps its records too and they work
  again when it re-registers; claims are untouched by both. No automatic
  volume removal was seen, so the task adds none.
- Job removal (`DeleteJobTxn`, which serves purge and job garbage
  collection) deletes the job's claims in the same transaction. A plan result
  no longer writes a claim for a job that is gone.
- Volume delete follows the owner decision of 2026-11-21: it removes the
  volume's claims, and the state store refuses it while an allocation that
  the client has not reported terminal uses the volume.
- Node handling needed no code. Tests pin that deleting a node keeps records
  and claims and that the scheduler does not move a group off a down or
  missing node's claimed volume.
- There are still no Raft messages or RPC endpoints for volumes and claims;
  everything here is state store level. They come with 4.2 and 4.3.
- Open, for later tasks: the delete operation must refuse a volume on a down
  or unknown node unless forced, as observed (4.3); the plan applier counts
  only server-non-terminal allocations as writers while the scheduler and
  the delete count until client-terminal (6.1); a purge followed by a
  re-register of the same job ID before a stale plan applies lets the stale
  claim attach to the new job (6.1); deleting a namespace does not check for
  claims, which is safe only because jobs must be gone first (6.1).
- Review returned MINOR; the orchestrator corrected table cases that were
  named running but tested pending, and reflowed a comment.

PATTERN: tests - A fixture helper that sets a default status before the
mutate callback can make case names lie; check each table case reaches the
state it names.

## 2026-11-22 — Phase 3 merged; sweep, code review and requirements check

- Phase 3 merged with PR #78 (`1e0ff5f63f`) and is archived. The owner asked
  for a review of the merged work before Phase 4: do the tests test, is the
  code good, are the right things being built. Nothing below is fixed yet.
- Comments: no task or phase references in the Phase 3 code. One passage of
  the provenance record still gave the old volume delete rule and was
  corrected. No block was compressed.
- Invariants: four agents wrote 172 one-edit breaks; the orchestrator ran
  them one at a time through `go test -overlay`. 139 fail a test. 33 survived
  and went to three verifiers told to refute them: 26 are confirmed gaps and
  7 were refuted (three equivalent mutants, two inherited lines, one
  unreachable guard, one caught by a test in another package).
- Confirmed gaps, client mounts (11):
  - nine wiring breaks with one cause: nothing tests the chain client, alloc
    runner, task runner. With any link removed the hook falls back to the
    captured node set, without the namespace filter and without the wait.
    High.
  - no test calls the hook's `Prestart`; an ignored volume error would start
    the task without its volume. High.
  - the log test cannot fail: in text format the map prints as pointers. In
    JSON format the paths appear. Low.
- Confirmed gaps, plan applier and claims (5): a claim of another task group
  suppresses this group's claim (two breaks, no fixture has two groups); the
  skip check can match a job whose ID starts with the candidate's; the
  applier's namespace lookup (every fixture uses the default namespace);
  claims of a volume whose ID starts with the deleted one (low while IDs are
  UUIDs).
- Confirmed gaps, node selection (4): an explicitly named node with a name
  conflict or without the plugin; the order of the first two rules; the
  tie-break counting every namespace.
- Confirmed gaps, scheduler (6): only the first of several requests for one
  source is checked (high); the system stack passing the job ID for sticky;
  three fail-closed branches on state errors; missing before not-ready.
- Code review, defects to confirm with a failing test:
  - the volume hook returns an error when its wait is cancelled by shutdown
    or kill; the task runner treats that as a failed start and kills the
    still-running task. The Vault and template hooks return nil there.
  - `upsertPlanResultsClaims` refuses an index not above the claims index;
    the leader's optimistic apply can hit that right after another claims
    write, and the worker is told a committed plan failed.
  - a volume with an empty node ID makes the in-use check scan every
    allocation inside the Raft apply.
- Code review, design holes:
  - preemption: an evaluation can preempt a single-writer holder and place
    its own writer on the volume while the holder still runs.
  - disconnected clients: an allocation in status unknown holds its claim, so
    the replacement of a sticky group may go to another volume.
  - the applier accepts a placement when the node no longer advertises the
    volume; a volume delete can land between plan evaluation and plan apply.
  - a volume not ready when the first restore ends fails the running task
    that uses it.
  - sticky state reads grow with the square of the group size.
- Requirements check: US-009 and US-010 pass at scheduler, applier and state
  level. Planning problems: the section 6.4 state machine is defined
  nowhere; tasks 4.2 and 4.3 say HTTP but must add Raft commands, RPCs and
  ACL enforcement; open items live only in this log; host paths of every
  namespace are in the node object (US-014); the ledger validator cannot mark
  a row implemented; DHV-B-167 (scale-up prefers unclaimed volumes) is
  stronger than the rule; US-017 AC2 (no new fields to old peers) was dropped
  without an owner decision.

PATTERN: sweep - A queue of background jobs that each wait with `pgrep -f`
on a pattern in their own command line never starts. Run batches in one
sequential command.

PATTERN: tests - Tests that build a struct by hand or call an inner function
leave the constructor and the entry point untested. One test per feature
must go through the real entry point.

## 2026-11-22 — Phase 3 review follow-up: defects fixed, gaps tested

- Owner decision: fix the confirmed defects and add a test for every
  confirmed gap, as after the Phase 2 sweep. The design holes and the
  planning problems listed above are not touched; they need owner decisions.
- Cancelled wait. The volume hook returns nil, without mounts, when its wait
  for the restore is cancelled, and prestart stops running later hooks once
  the task is being killed or the agent is stopping. Tests through
  `NewTaskRunner` failed on the old code: a kill or a shutdown during the wait
  marked the task failed, and a restored running task was killed. The second
  change touches inherited task runner code; the whole alloc runner test
  packages pass with it.
- Plan claims. The refusal of an apply index not above the claims table
  index is removed; the advisor showed from the Raft library in use that the
  optimistic index can equal the table index or trail it by more than one.
  The table index never moves backwards.
- Node-less volume. The early return saves a scan of every allocation. It
  could not give a wrong result: allocations without a node are not in the
  node index. Its test documents the behaviour and cannot fail without it.
- Tests for the 26 gaps, plus five missing cases of the claim skip rule, a
  replacement for an assertion that could not fail, and tests for two rules
  in inherited or unreachable code (per-alloc mount source, nil restore
  function).
- Final run of the 33 breaks that had survived: 30 fail a test. The other
  three are the refuted ones (two equivalent mutants on the attachment mode,
  one inherited line). 169 of 172 breaks are caught.
- Seen and left alone, inherited code: `allocRunner.AllocState` writes task
  states without its lock before the first task update, and
  `updateStateImpl` and `TaskRunner.Kill` write the task state without the
  lock while it is read or persisted. The new tests read state through the
  state updater and the state database to stay clear of them.
- A fresh task killed during the wait ends dead and not failed, with the
  caller's killing event and no killed event, because there is no driver
  handle to kill.
- Review returned MINOR for both halves.

## 2026-11-22 — Planning pass before Phase 4

- The follow-up to the Phase 3 review merged as `77e9efa0fb` (PR #79).
- Owner direction: the open cases are decided for Wander on their merits, not
  by observing another product. No observation run was made for them.
- Owner decisions, recorded in the PRD: never preempt the writer of a volume
  for another writer; a sticky claim stays with its volume while the client
  is disconnected; a running task is kept when its volume is not ready after
  an agent restart; node read lists a dynamic volume only for tokens that may
  read host volumes in its namespace.
- Decided by the orchestrator as the conventional choice, open to change:
  the new Raft commands are refused until every server meets the minimum
  version (US-017); the plan applier re-checks the volume at apply time; the
  cost of sticky reads is measured and bounded in 6.1; DHV-B-167 is reworded
  to the rule that is implemented.
- PRD section 6.4 now holds the state machine. The states exist as labels in
  the model; only `ready` is used by code so far.
- Tasks: 3.8 to 3.10 carry the three scheduling and client decisions. Phase 4
  is split into server work and HTTP work and grew from four tasks to nine.
  Every open item of the Phase 3 review now sits on a task.
- Not on a task: the two data races in inherited alloc runner and task runner
  code. They are outside this feature.

## 2026-11-22 — Task 3.8 complete

- The hole: both writer checks used a set of allocations without those the
  plan preempts, so a plan that preempted the holder for another placement
  could put a second writer beside it. The path where the holder is preempted
  for the writer itself was already closed, because the volume check runs
  before ranking; a test now pins it.
- `DynamicHostVolumeWriterHolders` builds the holders for both checks: stored
  allocations that are not client-terminal, less the plan's stops, plus the
  plan's placements. Preempted allocations stay in, as their stored copies,
  because the plan carries only stubs without job or task group.
- Resource fitting is unchanged: `ProposedAllocs` and the applier's proposed
  set still treat preempted allocations as gone.
- One existing applier case expected the old behaviour and now expects a
  writer conflict.
- The harness test depends on a random group order (about one run in five
  hits the bug on the old code), so it runs the scenario 50 times.
- Review: MINOR. Open coverage gaps: no test through the system scheduler,
  and the applier cases go through `evaluateNodePlan`, not `evaluatePlan`.

PATTERN: scheduler - Preemption entries of a plan are stubs without job or
task group. A rule that needs the job of a preempted allocation must read the
stored copy.

## 2026-11-22 — Task 3.9 complete

- The hole: an allocation in client status `unknown` counted as live, so its
  claim was not free and the replacement could take another volume of the
  name with a new claim.
- The rule, in `DynamicHostVolumeStickyLiveAllocs` and so in both the
  scheduler and the plan applier: an `unknown` allocation does not hold its
  sticky claim. The claim is free, the rule forces placements onto its
  volume, and the node is not ready, so they wait. The writer rule and the
  volume delete still count an `unknown` allocation.
- Ordering fix in the same helper: a plan copy now replaces the stored copy
  before it is dropped as not live. Before, a terminal or `unknown` copy in
  the plan left the running stored copy counted.
- Behaviour change, recorded in the provenance row: a scale-up during the
  disconnect also waits. After reconnect and before the client reports, a
  concurrent placement may land on the same volume beside the original; it
  does not split the data and the writer rule still applies.
- Without `max_client_disconnect` the allocation is lost and the replacement
  already waited; a test pins it.
- Review: MINOR. The reconnect test now also asserts that the group needs no
  placement, and the provenance basis label was aligned.
- Seen and left alone: a data race in inherited plan-apply and
  garbage-collection tests, present on `main`.

## 2026-11-22 — Task 3.10 complete

- The volume hook tells a restored running task from a start by the live
  driver handle, as the inherited remote task hook does. With a handle and a
  volume still missing after the restore wait, it logs the missing sources
  at warn level and returns without mounts; the driver already holds them.
- Without a handle (a fresh start, a failed recovery, or a later restart in
  the same allocation, which clears the handle) the error is unchanged.
- Inherited behaviour change, recorded in the provenance row: the hook
  cannot tell a static name that is not configured from a dynamic volume that
  is not ready, so a restored running task with a missing static name also
  keeps running. Before, it was killed once the restart policy ran out.
- Review: MINOR. The log test now holds another volume with a path, so its
  no-paths assertion can fail; the missing-volume row of the provenance
  record names the exception.

## 2026-11-22 — Task 4.1 complete

- A contract assertion may carry an optional `implementation` key,
  `implemented` or `verified`. The validator refuses it on an unresolved
  assertion and when any of its tests is not implemented, so one facet of a
  row can be marked done while the others stay open.
- DHV-B-167 now states the Wander scale-up rule as a requirement, and
  DHV-T-167 points at `TestServiceSched_DynamicHostVolume_StickyScaleAndFresh`.
  The provenance record has a Scale-up row.
- The fixture check accepts test cases that are planned or implemented.

## 2026-11-22 — Release rehearsal hang

- The packaged Linux lifecycle rehearsal on `main` hung on every push since
  #79 and was cancelled. Its stop waited without a limit. A dispatched run
  with a 60 second stop limit failed instead with a 500 from the variables
  read after the first server of the clean install restarted. The fix and the
  log dump are in their own pull request; the cause is not yet known.

## 2026-11-23 — Release rehearsal hang resolved

- The 500 was a keyring replication race inherited from 1.6.5: after a
  leader restart the new leader lacks the root key until its replicator
  copies it, about a second. The marker read now retries for 30 seconds and
  a stop that hangs is bounded and dumps the agent log. Merged as #85.

## 2026-11-25 — Task 4.2 complete

- `HostVolume.List` and `HostVolume.Get`, registered next to the CSI volume
  endpoint; `GET /v1/volumes?type=host` dispatches from the CSI list handler
  and `/v1/volume/host/` is a new route. Inherited files: one line each in
  `nomad/server.go`, `command/agent/http.go` and
  `command/agent/csi_endpoint.go`.
- host-volume-read is checked after forwarding. The wildcard list follows
  `Job.List` (allowed namespaces plus a namespace filter first), not
  `CSIVolume.List`. The list stub has no host path; read returns the full
  record. The policy is in the provenance record, Read API.
- Review: MINOR. Four policy points had no test (the empty list for a token
  whose readable namespaces do not exist, the index clamp, NUL in a list key,
  HTTP prefix/paging/filter) and one subtest was vacuous. A fix round added
  tests for all of them, each shown to fail with its guard removed.
- Inherited defect found, not fixed here: `CSIVolume.List` with namespace `*`
  passes the ACL check when any one namespace allows a CSI list capability
  (or list-jobs), then iterates every CSI volume with no namespace filter, so
  a token scoped to one namespace sees CSI volume stubs of all namespaces.
- Deslop: the remaining groups are the RPC preamble every endpoint repeats
  and table setup in the tests.

PATTERN: acl - a wildcard namespace list must filter per namespace with the
allowed-namespaces helper before the filter expression and pagination; the
CSI volume list is not a safe model for this.
PATTERN: workflow - a reused workflow script must take its risk and review
checklists from args; a hard-coded list from an earlier task told the advisor
that this task's work belonged to later tasks.

## 2026-11-26 — Task 4.3 complete

- Five Raft commands (types 100-104) for upsert, outcome, update, mark
  deleting and remove, with the transition table checked inside the state
  store apply. Register starts in pending and uses the outcome command.
- Owner decisions of 2026-11-25: servers gossip the product version in the
  serf tag `wander_version` (build stays 1.6.5), and the commands are refused
  unless every server in the region carries 0.1.2 or later, prerelease
  ignored. Submission goes through `dynamicHostVolumeRaftApply`.
- Review: MINOR. A fix round made update refuse changes to the server-owned
  fields (host path, capacity, diagnostic, attachments), bounded the
  diagnostic on create, tested that the agent sets the tag from the product
  version, and made the message-type uniqueness test evaluate every constant.
  The orchestrator extracted the repeated key-and-lookup step into
  `dynamicHostVolumeWriteLookup` after Deslop.
- For 4.6: the create RPC must read the state back after a repeat, because a
  repeat on a deleting or failed volume is a no-op in the apply.
- Inherited race, not fixed: 25 tests in `nomad/core_sched_test.go` replace
  `fsm.timetable.table` while the server runs, which `-race` reports; the
  test added with #78 copied that idiom.
- CSI wildcard list leak fixed separately in #89.

PATTERN: state - check transitions inside the state store apply, not in the
RPC, so a replayed log entry cannot make an illegal move.
PATTERN: codegen - after adding structs to nomad/structs, run go generate in
that package and test with -tags codegen_generated; CI builds with the
generated msgpack codecs and a stale file fails there only.

## 2026-11-26 — Task 4.4 complete

- #88, #89 and #90 merged. Both #88 and #90 first failed CI: neither had
  regenerated `structs.generated.go`, and local tests ran without the
  `codegen_generated` tag.
- Volumes move between ready and unavailable inside the node transaction,
  hooked at the end of `upsertNodeTxn`, in `updateNodeStatusTxn` and per node
  in `deleteNodeTxn` (one line each in inherited code). New file
  `nomad/state/state_store_dynamic_host_volume_node.go`, and a `node_only`
  memdb index on NodeID so a node write costs one lookup.
- Owner decision 2026-11-26: `disconnected` counts as down, as do `down` and a
  deleted node; `initializing` does not. The restart flap (ready, unavailable,
  ready while a client restores) is accepted policy; running allocations are
  not stopped.
- The derivation must ship in the same release as the 0.1.2 gate; otherwise
  the gate's minimum version must rise.
- Review: MINOR. A fix round added the node-only index and a requested-state
  fixture that exercises the state filter. The orchestrator made a disallowed
  transition skip the volume instead of failing, since the inherited node
  writes swallow errors and would drop the whole node update.
- 4.5 looks largely covered by the plan applier re-check from #75; check
  whether a deleting-volume race test exists before planning it.
- Deslop was not running; not checked.

PATTERN: state - a hook called from an inherited node write must never return
an error on data: UpsertNode and DeleteNode swallow errors and drop the whole
node update on every server.

## 2026-11-26 — Task 4.5 complete

- #93 merged. Most of the apply-time re-check was already on main from #75;
  this task adds proof through real entry points (MarkDynamicHostVolumesDeleting,
  UpsertNode, UpdateNodeStatus, evaluatePlan with two nodes) and closes one gap.
- Gap: a placement whose source the node no longer advertises skipped the
  check, so a dropped volume could still be placed on in the window between
  scheduling and apply. The applier now looks the source up by namespace,
  node and name (new `DynamicHostVolumeByNodeName`) and refuses it if a dynamic
  record exists. A source with no record is static and keeps the inherited rule.
  This follows PRD 6.4 ("exists, is ready and is on the node of the placement").
- A down or disconnected node is refused by the inherited node check first, so
  that case has no volume-specific reason; recorded in provenance.
- PATTERN: tests - a criterion like "not rejected" cannot be proven by disabling
  the check; pick the mutation that would wrongly reject (remove the skip).
- PATTERN: review - after removing a guard, grep the doc comment for claims the
  guard made.

## 2026-11-26 — Task 4.8 complete

- Node.GetNode, Node.List (with and without fields) and NodePool.ListNodes
  show a dynamic host volume only when the token may read host volumes in
  every namespace holding a record with that ID on the node. Static volumes
  stay. ACLs off, client identity and management see everything. An
  advertised ID with no record is hidden. New Wander helper
  `nomad/host_volume_node_read.go`; one hook in each inherited endpoint.
- NodePool.ListNodes was missing from the task; the advisor found it.
- Owner decision 2026-11-26: the Node event stream strips dynamic host
  volumes for every subscriber, management included, because the broker
  shares one payload per event (`nomad/state/events_dynamic_host_volume.go`,
  two hooks in inherited `events.go`).
- The volume lookup takes no watch set, so a change to a volume record alone
  does not wake a blocked node query; recorded in provenance.
- PATTERN: security - Node.Sanitize returns the stored pointer when SecretID
  is empty, and Node.Stub shares the HostVolumes map; build a new map and
  copy the node before replacing a field.
- PATTERN: security - a shared event payload cannot follow a per-token rule;
  find every stream topic that carries a filtered field.
## 2026-11-26 — Task 4.6 split; 4.6a complete

- The advisor judged 4.6 too large for one change and split it: 4.6a client
  create handshake and routing, 4.6b server create/register/update RPCs with
  ACLs, 4.6c leader retry, 4.6d HTTP and contract.
- 4.6a: client RPC HostVolume.Create; Manager.Create answers a repeat with the
  same ID, namespace, name, node and plugin from the stored record without
  running the plugin (needed before leader retry can be safe); a differing
  repeat is `create_mismatch`. Manager.Create now validates the record before
  the plugin runs. Server endpoint ClientHostVolume.Create/Register routes to
  the node like ClientCSI, server certificate only; tests cover the TLS and
  Authenticate refusals.
- Three existing manager tests encoded "a repeat runs the plugin again"; they
  were rewritten to keep their intent, not deleted.
- Owner decisions 2026-11-26: HTTP shapes for create/register/update come
  from public API docs as interface evidence (SRC-api); update through create
  or register needs that endpoint's own capability; an update is recorded only
  and not sent to the plugin.
- PATTERN: client - a create that may be retried must answer a repeat from its
  stored record before any side effect, or a lost reply provisions twice.
- PATTERN: security - an endpoint whose only access control is the TLS
  certificate level needs a TLS test, or deleting the check passes CI.

## 2026-11-26 — Inherited RPCContext.NodeID race fixed

- One client connection runs its RPCs concurrently; six node RPCs each
  check-and-set RPCContext.NodeID with no lock while addNodeConn and
  removeNodeConn read it. Under -race any test with a real client could fail.
  Fixed with a mutex and two helpers (bindNodeID sets once, nodeID reads) in
  nomad/rpc.go, used at the six sites and in client_rpc.go. A new test runs
  UpdateStatus and GetClientAllocs concurrently on one context: it failed 3 of
  3 runs under -race before the fix, and passes after it.
- Still open, test-only and inherited: TestClientEndpoint_UpdateStatus_Reconnect
  shares one msgpack codec between goroutines (node_endpoint_test.go 864/945/
  964) and races under -race.
## 2026-11-26 — Task 4.6b complete

- #94, #95 and #96 merged. Server HostVolume.Create and HostVolume.Register
  (nomad/host_volume_create.go): new volume and update by existing ID, every
  write through dynamicHostVolumeRaftApply, client call made after the
  placement lock is released, every reply read back from state. A server
  coordinator serialises placement and tracks in-flight volumes for the
  coming leader retry.
- Owner decisions 2026-11-26, accepted as built: plugin ID and node pool are
  immutable on update; a create where every candidate uses the name is 400
  name_conflict with no write; only ready volumes can be updated (409).
- Not tested: a refused failed-outcome write on the no-eligible-node path; it
  shares leftError with the tested pending path and would need a production
  test hook.
- Inherited data race found: n.ctx.NodeID written in Node.UpdateStatus and
  read in GetClientAllocs on one connection. Any test with a real client can
  fail under -race. Owner decision: fix in a separate PR before 4.6b merges.
- Watchers: GitHub leaves mergeStateStatus UNKNOWN after checks finish; poll
  the checks only.
- PATTERN: tests - a fixture volume on a node a test client also updates can
  be moved to unavailable under the test; put fixtures on a node no client
  touches.

## 2026-11-26 — Task 4.6c complete

- Leader-only reconciler (nomad/host_volume_reconcile.go) drives volumes
  left requested or pending to ready or failed. Started in
  establishLeadership and stopped in revokeLeadership (two lines in inherited
  leader.go); start stops any running copy, because leaderLoop's reassert path
  calls establishLeadership again with the same stopCh.
- Shares the coordinator in-flight set with the RPCs; re-reads the record and
  requires the same ModifyIndex after marking it in flight.
- Policy: backoff 1s doubling to 60s with jitter; bound 10 minutes from
  ModifyTime or the last version-gate refusal, at least one attempt on this
  leader first, then `retry_limit_reached`; unknown node fails at once with
  `node_not_found`; a refused outcome is dropped; the version gate waits.
- A client call past its deadline keeps the volume in flight until it
  returns, and its real answer is recorded, so a slow success never leaves an
  orphan behind a failed record. RPCs on that volume get 409 meanwhile.
- Owner decision 2026-11-26: the assign step stores the node's pool when the
  requested pool is empty or all; a named pool never changes. FSM change, so
  it must ship in 0.1.2.
- TestHostVolumeCreate_ACL flake was pre-existing on main: a client node write
  moves a created volume to unavailable during a denied call. Fixed in the
  test by repeating the denied call when the nodes index moved.
- Process slip: the worker wrote the code before the tests; mutation runs
  stand in for failing-first evidence.
- Still open, inherited: TestCoreScheduler_JobGC_StoppedRemovesDynamicHostVolumeClaims
  races under -race (TimeTable write in the test vs the FSM), and repeated
  establishLeadership trips a race in nomad/drainer.
- PATTERN: reconcile - an age bound measured from a stored time counts every
  wait; exclude waits the bound should not count explicitly.
- PATTERN: reconcile - never record failed while a client call is still out;
  a late success becomes an orphan.
## 2026-11-26 — Task 4.6d complete

- PUT and POST /v1/volume/host/create and /register return {Volume, Warnings}
  with X-Nomad-Index; an existing ID updates through the same calls.
- Evidence: the public API page read on 2026-11-26 (new source
  SRC-api-bodies) for paths, ACLs and the request and response shapes only;
  the worker had no web access and got the facts in its brief.
- Wander policy: unknown fields ignored and named in Warnings; PolicyOverride
  has no effect and says so in Warnings (no sentinel-override needed); body
  namespace used when the query has none; a failed create or register is
  HTTP 200 with the failed volume; fixed 400 texts; body limit 1 MiB; a
  repeated top-level key is refused; `create` and `register` are reserved.
- The body decodes into an agent-local struct, so top-level AuthToken,
  Namespace or Region keys cannot set RPC fields.
- Not covered by an HTTP test: create to ready (needs a client plugin root);
  forwarding of coded errors is characterised only.
- Inherited flake: TestWorker_dequeueEvaluation can hang in
  EvalBroker.waitForSchedulers until the package times out; reproduced on
  main (30 runs) and seen once in CI on #99.
- PATTERN: http - decoding a body straight into an RPC request that embeds
  WriteRequest lets the body set AuthToken and Namespace; decode into a local
  struct.

## 2026-11-26 — Task 4.7 split; 4.7a complete

- #99 and #100 merged; all of 4.6 is on main.
- 4.7 split into 4.7a client delete/deregister handshake and routing, 4.7b
  server delete/deregister RPCs, 4.7c leader retry of deleting records plus
  orphan detection, 4.7d claim list/delete RPCs, 4.7e HTTP.
- 4.7a: separate client HostVolume.Delete and HostVolume.Deregister; a volume
  the client does not hold answers success with no plugin run; deregister
  never touches the directory; a client store that failed to load refuses
  deletes with an internal error, so the server never drops a record for a
  directory that still exists. Manager.Delete now takes a DeleteRequest.
- Owner decisions 2026-11-26: force keeps the in-use refusal and is only for
  a down, disconnected or unknown node (400 on a ready node), for delete and
  deregister; cross-kind delete/deregister is refused with 400; deleting
  records retry forever, capped at 60s, last error stored; the late-create
  race is fixed in 4.7c, not only documented.
- PATTERN: client - "not held" may only mean success when the client's store
  loaded; otherwise a read failure turns into silent data loss on the server.

## 2026-11-27 — Task 4.7d complete

- #101 merged. HostVolume.ListClaims (host-volume-read, wildcard namespace
  filtering across pages, claim ID prefix, job, group and volume filters,
  blocking on the claims table index) and HostVolume.DeleteClaim
  (host-volume-write, new Raft type 105 behind the version gate).
- A claim is held while any non-client-terminal allocation of its job and
  group uses its volume; the stored AllocationID only names the first
  allocation, so checking it alone would let a replacement lose its claim.
  Checked in the state apply; the RPC pre-checks so a refusal writes nothing.
- Unknown claim is 404 (the observed binary returned 500; deliberate).
- Public name AllocID versus stored AllocationID: mapping left to the HTTP
  task.
- Inherited code: one line each in helper/raftutil/msgtypes.go and fsm.go.
- PATTERN: tests - a determinism test that deletes the only row compares two
  empty tables; seed rows that survive and apply the same encoded bytes.

## 2026-11-27 — Task 4.7b complete

- #102 merged. Server HostVolume.Delete and HostVolume.Deregister
  (nomad/host_volume_delete.go) with the owner's force, in-use and
  cross-kind rules. Deregister needs host-volume-delete.
- MarkDynamicHostVolumesDeleting (type 103) now also refuses a volume in
  use, so an allocation the plan applier commits between the RPC check and
  the mark cannot have its storage deleted. Changes an apply result; safe
  only because 103 had no caller before and 0.1.2 is unreleased.
- A client rejection returns 502 with a reason code from a fixed list,
  never the client's message.
- Review rejected twice: the delete tests created fixtures through the real
  create RPC, which depends on the test client's fingerprinted plugin
  attribute; fixtures are now seeded in state. Workers again skipped tests
  first (third time this phase); a mutation pass of seven mutations stood
  in, all caught.
- Owner decision 2026-11-27: audit log lines are task 4.7f.
- Flake seen once in review: TestHostVolumeReconcile_VersionGateNotCounted
  (timing; not seen in later runs).
- PATTERN: tests - do not build fixtures through an RPC that depends on
  fingerprinted client state; seed the records the test needs.

## 2026-11-27 — Task 4.7c complete

- #103 merged. The leader reconciler now drives deleting volumes: in-use
  check before the client call, the right client call (delete or
  deregister), removal through type 104. Retried forever, backoff capped
  at 60s, never recorded failed; the last error is a fixed code
  (client_unreachable, node_not_found, volume_in_use, or the client's
  listed reason) written only when it changes.
- The outcome command (type 102) now accepts deleting from deleting and
  sets only the status description. Owner accepted 2026-11-27: changes an
  existing apply, so 4.7c must ship in 0.1.2.
- Late-create race fixed on the client: delete and deregister persist a
  tombstone (24h retention, separate bolt bucket); create and register
  refuse a tombstoned ID with volume_deleted before any plugin runs; a
  store that failed to load refuses creates. Inherited client/state files
  extended.
- Owner accepted 2026-11-27 two edited existing tests:
  TestHostVolumeReconcile_OutcomeRefused (client rejects so the volume
  stays deleting) and TestManager_StaleResultDoesNotOverwriteNewerRecord
  (lifts the tombstone before re-creating).
- Orphan detection was not in the delivered work; owner decision
  2026-11-27: new task 4.7g, detect and show orphans, operator removal,
  no automatic deletion.
- Tests first mostly held; three reconciler tests were shown failing only
  by mutation. Review MINOR, one fix round: write-on-change counted by
  applies, backoff cap asserted with a lower bound, log capture, tombstone
  ID rule aligned with ValidateID.
- PATTERN: tests - write-on-change asserted through ModifyIndex is vacuous
  when the apply already makes a repeat a no-op; count the applies.
- PATTERN: tests - a backoff-cap test needs a lower bound, not only an
  upper one.

## 2026-11-27 — Task 4.7f complete

- #106 merged (4.7c). Audit lines: nomad/host_volume_audit.go, one Info
  line "volume operation" per volume-changing call under
  nomad.dynamic_host_volume.audit (the nomad. prefix kept, consistent
  with other server subsystems; owner may still ask to drop it).
- Keys: actor (accessor ID, anonymous, management with ACLs off,
  workload:<alloc>, client:<node>, unauthenticated, leader for the
  reconciler), namespace, volume_id or claim_id, operation, outcome from
  a closed set, reason only for client_rejected, force=true only when
  used. Deferred after the forward block, so a forwarded call logs once
  on the leader; the reconciler logs only when it settles a volume.
- First review REJECT: a new table test set its in-use allocation on the
  live mock client's node 15 steps before the delete; fixed by writing it
  right before the step. Full suite green 3 of 3.
- Owner decision 2026-11-27: DHV paused for task S.1 (tracked
  privately until fixed).
- PATTERN: tests - fixtures that depend on a live mock client must be
  written right before the step that relies on them.

## 2026-11-28 — Task 4.7e complete

- An ACL fix merged to main (2768122d01);
  DHV resumed. #107 merged (4.7f).
- HTTP: DELETE /v1/volume/host/:id/delete and /deregister (Wander), with
  force parsed strictly (only one value, exactly true or false);
  GET /v1/volumes/claims, blocking, documented filters and paging, public
  field names (AllocID), [] when empty, filter refused, claim_id and a
  differing prefix refused; DELETE /v1/volumes/claim/:claim_id (plural
  path only, the singular sample path is 404 as observed). Coded RPC
  errors pass through unchanged.
- Review REJECT then MINOR: a CSI regression test failed every run while
  reported green, paging asserted only in aggregate, contract rows named
  the wrong test (split into DHV-T-203..205). Reviewer mutation run: 13
  of 13 mutants killed.
- PATTERN: review - rerun focused tests; a worker's green report can be
  false.
- PATTERN: tests - assert per-page sizes in paging tests.
- PATTERN: contract - rewriting dynamic-host-volumes.json with json.dump
  reformats the whole file; keep its hand layout (one compact line per
  source and test case, behaviours with compact assertion values).
## 2026-11-28 — Task 4.7g complete

- Owner decisions 2026-11-28: list endpoint plus a later CLI; removal
  needs an explicit mode (delete runs the plugin delete, forget drops the
  client record and keeps the data), no default; the client advertises
  each dynamic volume's namespace.
- An orphan is an advertised dynamic volume ID with no record on that
  node, computed on request: HostVolume.ListOrphans and
  GET /v1/volumes/host/orphans; HostVolume.RemoveOrphan and
  DELETE /v1/volume/host/orphan/:node_id/:volume_id?mode=. No Raft write;
  one audit line (orphan_delete, orphan_forget). Refused with 409 when a
  record exists (re-checked before the client call) or a live allocation
  mounts it, 404 when no longer advertised, 400 for a registered orphan in
  delete mode.
- Client Forget drops either kind without a plugin and writes the
  tombstone. Client Delete and Deregister now also refuse with
  volume_in_use while a live allocation mounts the volume; the leader
  retry keeps such a volume deleting.
- Review MINOR, one fix round: inherited files listed in full, authorise
  before the mode refusal (403 before 400), old-client namespace limit
  recorded, end-to-end plugin delete test. Contract rows renumbered to
  DHV-T-206..212 so they do not clash with the claims HTTP branch.
- PATTERN: rpc - authorise before validating request fields, so a caller
  who may not act learns nothing from a 400.

## 2026-11-28 — Task 4.9 complete

- #108 (4.7e), #109 (4.7g) and #110 (gosec gate on changed lines) merged.
- api/host_volumes.go: Client.HostVolumes() with List, Info, Create,
  Register, Delete, Deregister, ListClaims, DeleteClaim, ListOrphans and
  RemoveOrphan. Update is Create or Register with an ID set. force is sent
  only when true; the orphan mode is a typed constant and anything else is
  refused before a request is sent, as are empty IDs and a nil volume.
- api.HostVolumeInfo gains ID and Namespace (inherited api/nodes.go).
- Contract tests against an httptest server compare method, escaped path,
  full query and JSON body; a round-trip test in command/agent fills every
  server field by reflection and compares both ways, so a renamed or
  dropped field fails. One integration test drives the real agent.
- Review PASS with nits: Info("create") reaches the write handler (IDs are
  UUIDs); the integration test does not drive Create, Delete, DeleteClaim
  or RemoveOrphan, which the contract tests cover.
- PATTERN: tests - a reflection filler that sets every field, checked to
  have done so, makes a wire round-trip test catch drift.

## 2026-11-28 — Task 5.1 complete

- #111 (4.9) merged; phase 4 complete. Public CLI pages read as
  interface evidence (SRC-cli, v2.1.x, 2026-11-28).
- volume init -type host|csi (default csi) with -json; host specs in HCL
  v1 or JSON (one decoder, as the CSI path), from a file or stdin, into
  api.HostVolume; unknown keys refused with fixed text, also inside
  capability and constraint blocks. volume create prints the ID and
  monitors with a blocking Info until ready or failed; -detach, -verbose,
  -policy-override. volume register says no storage was created or
  modified. Update through an ID. CSI branches byte-identical.
- Review REJECT: init tests used ci.Parallel with t.Chdir and failed
  without CI=true; no real-agent test. Fixed, then MINOR: -detach help
  text, stdout/stderr split asserted, -verbose prints nine fields (a
  complete shared formatter comes with volume status).
- PATTERN: tests - run focused tests with CI unset too; ci.Parallel with
  t.Chdir or t.Setenv panics outside CI.
- PATTERN: tests - an httptest fake needs one real-agent test beside it
  to prove the paths and reply shapes.

## 2026-11-28 — Task 5.3 complete

- /ui/host-volumes and /ui/host-volumes/{id}?namespace=, sidebar entry
  "Host Volumes" after CSI; CSI pages unchanged. List: name, state,
  namespace, node, node pool, plugin or "None (registered)", capacity,
  claim count (counted by namespace and volume ID). Node filter in the
  handler; wildcard namespace passed through to the server; detail with
  namespace * is 404 before any API call. Claims that fail to load show
  a dash with "Claims unavailable" rather than failing the page.
- Detail: identity, status and diagnostics, placement, plugin,
  capacity, capabilities, constraints, attachments, claims, lifecycle.
  Host path and parameters only as Info returns them, escaped, sorted.
- Browser tests: a Go driver starts the server and runs a dedicated
  Playwright config with synthetic data for every state.
- Review MINOR, one fix round: handler tests through NewRouter with its
  middleware, a vacuous refute fixed, console errors checked in every
  browser test.
- Local tooling: the templ on PATH (v0.3.1118) is newer than go.mod's
  v0.3.977 and generates code that does not build; use make templ-deps
  or a v0.3.977 binary.
- PATTERN: tests - permission cases must go through the router; with
  ACLs disabled a missing middleware is invisible.

## 2026-11-28 — Task 5.2 complete

- #113 (5.3), #104 and #105 merged. volume status -type host|csi: host
  section first, prefix lookup across both types (server-side prefix on
  the host list), one match shows detail, several are listed; -short,
  -verbose, -json/-t. One formatter for status detail and create
  -verbose. With no -type a 403 or 404 on the host list leaves the host
  section out, so CSI-only tokens keep the inherited output and exit
  code; a 0.1.1 server answers type=host with 200 and null, which shows
  an empty host section.
- volume delete -type host: Delete for a plugin volume, Deregister for
  a registered one with "directory kept"; -force passed. volume
  deregister -type host. volume claim list/delete. volume orphan
  list/delete with -mode required; the wildcard namespace is refused
  before the prompt. Destructive host commands prompt on a terminal,
  -y skips, no terminal without -y refuses.
- Review MINOR, one fix round: the CSI exit code with no -type, and the
  orphan wildcard. 15 overlay mutations all killed.
- DHV-T rows renumbered to 233..274 after #113 took 218..232; parallel
  branches now take separate ranges (5.4 uses 300 upward).
- PATTERN: contract - give parallel branches disjoint DHV-T ranges up
  front; renumbering at merge time is avoidable work.

## 2026-11-28 — Task 5.4 complete

- #114 (5.2) merged. UI write actions on the host volume pages: create
  and register forms that check the server's required fields and show
  errors per field, a review step (register says the path is added to
  Wander state and its contents are not copied or modified), edit for
  ready volumes with only the server-updatable fields editable, delete
  (Delete for a plugin volume, Deregister with "directory kept" for a
  registered one), claim delete. Dialogs name the target and the effect
  on storage. Actions follow host-volume-create/-register/-delete/-write.
- Writes carry the namespace of the volume; the wildcard is refused.
  New POST routes refuse Sec-Fetch-Site cross-site and accept htmx,
  same-origin, or an Origin naming this host.
- Review MINOR. Fixed: a native form post behind a proxy that rewrites
  Host was refused; Sec-Fetch-Site same-origin is now trusted. Kept: a
  403 on a write shows an in-form banner naming the capability; the
  shared modalBridge gained a swap hook limited to data-hv-write; the
  form repeats form_field markup because that component has no id for
  aria-describedby.
- Follow-up to log: the existing variables, jobs and ACL forms have no
  CSRF token and rely on the SameSite=Strict cookie, which protects
  nothing when ACLs are disabled.
- PATTERN: ui - htmx does not swap 4xx bodies; opt in per element
  rather than globally.

## 2026-11-29 — Task 6.1 complete

- #115 (5.4), #92 (cron day-of-week, afreidah) and #116 (afreidah as
  code owner) merged.
- Audit first: in-use refusal (pre-check and raft apply), force limited
  to the down-node client check, concurrent deletes, leader loss
  (durable deleting state, reconciler on the new leader, client per-ID
  lock and tombstone), retries with the same ID, snapshot restore of
  requested/pending/deleting volumes, sticky claim de-duplication and
  exclusive writers were already built. Evidence recorded, and tests
  with real goroutines under -race added for each.
- Fix: plan apply rebuilt the sticky view once per placement,
  O(placements x claims). Now once per job and group per call; 10000
  claims went from 72 ms to 11 ms and 1.44M to 181k allocs. Pinned by
  TestPlanApply_StickyViewBuiltOncePerGroup.
- Owner decision 2026-11-29: a task group claim blocks delete and
  deregister even with no live allocation, force included; the text is
  "volume has a task group claim; delete the claim first" (409).
  Enforced in the pre-check and in the raft apply; a removal no longer
  deletes claims. A volume already deleting with a claim waits as
  volume_claimed without a client call. Plan apply also skips a claim
  on a volume marked deleting between evaluation and apply. The CLI
  -force help and summary now say what force does.
- Review MINOR, fix round as above. TestHostVolumeWrite_Concurrent...
  pins placeMu and the name check, not the CAS: an identical retry
  returns before the update apply.
- Known flakes, not fixed: TestHostVolumeRemoveOrphan_Audit and
  _Refusals fail when run with the other TestHostVolumeRemove* tests
  under -race with CI unset, and pass alone (also on main).
  TestCoreScheduler_JobGC_StoppedRemovesDynamicHostVolumeClaims races
  under -race: it writes fsm.timetable.table directly, copying the
  inherited core_sched_test pattern. TestHostVolumeReconcile_Leadership
  races with the drainer through establishLeadership (3 in 30 on
  main). CI does not run -race.
- PATTERN: review - a mutation that survives is a finding about what a
  test pins; name the mechanism in the test comment.

## 2026-11-29 — Task 6.2 complete

- #117 (6.1) merged. First 6.2 run stopped BLOCKED: the worker read the
  latest chat message (about the 1.0 PRD) as its task. Rerun with an
  explicit owner instruction in the scope.
- Metrics (all labels from closed sets; never volume name, ID, path,
  parameters, job, node or error text, pinned by in-memory sink tests):
  nomad.host_volume.operation{operation,outcome} counted in the audit
  hook, so metric and audit line share one outcome; leader-only gauges
  nomad.host_volume.volumes{namespace,state} and .claims{namespace};
  nomad.host_volume.reconcile{outcome}; nomad.host_volume.plan_rejected
  {reason: unusable|writer|sticky}; nomad.scheduler.host_volume_filtered
  {reason} with explanation templates unchanged; client plugin duration
  and counter {plugin_id,operation,outcome}, plugin health and tombstone
  gauges.
- Diagnostics: sanitize() adds a fixed truncation marker within the
  256-byte cap; the FSM 1024-byte bound is unchanged (raft determinism).
- Audit: claim delete now records volume_id beside claim_id.
- Review MINOR. Process deviation: tests were written with the code,
  not red-first; 27 overlay mutations plus 6 by the reviewer were all
  caught. Fixed: stale gauges on a former leader documented; two sink
  tests now compare only their own metric names.
- Inherited code: one line in leader.go, the rejection count in
  plan_apply.go, codes beside the reason text in scheduler/feasible.go,
  one gauge call in client/fingerprint/plugins_host_volume.go.
- PATTERN: workflow - put an explicit owner instruction in the scope;
  agents may read the latest chat message as their task.

## 2026-11-29 — Task 6.3a complete

- #118 (6.2) merged. Owner chose CI on ubuntu amd64 and arm64 for the
  end-to-end suite and the 0.1.1 upgrade path only.
- integration/ suite: ACLs on (TestMain bootstraps, existing tests use
  the management token; client healthcheck moved to /v1/status/leader),
  clients get host_volumes_dir, host_volume_plugin_dir and Prometheus
  metrics. Nine scenarios: plugin create/delete, register, a job writing
  then reading (exec driver; raw_exec cannot mount), sticky claim on
  three clients over five replacements with the claim blocking delete,
  namespace and ACL isolation, client restart, leader failover during a
  delete with one plugin delete (client Prometheus counter), node down
  with force delete and orphan removal, delete versus deregister.
- Stickiness proven: a binary built with -overlay making
  DynamicHostVolumeStickyAllowed return true fails the test (a second
  claim); the correct binary passes. Full suite 17/17 on arm64 locally.
- .github/workflows/integration.yml: ubuntu-24.04 and ubuntu-24.04-arm,
  path-filtered PRs, nightly, dispatch, SHA-pinned actions. The
  Makefile target builds for the host architecture.
- Owner decision: block-device stays rejected at job validation
  (DHV-B-174); block-device support is follow-up B.1.
- Release gaps recorded on the 6.3 row for the 6.4 gate.
- PATTERN: tests - break the shared rule both callers use when proving
  an end-to-end test; breaking one caller only tests the backstop.

## 2026-11-29 — Task 6.3b complete

- #119 (6.3a) merged.
- TestUpgrade_Rolling (build tags integration and upgrade, own Compose
  project and image) starts the stack on the published 0.1.1 linux zip,
  checked against sums pinned in integration/upgrade, and upgrades each
  node in place (symlink to the checkout binary, agentctl restart), so
  data dirs, node IDs, Raft peers and published ports survive.
- Gate: create and register through an upgraded server with an upgraded
  leader and a live 0.1.1 server return 503 with no record left. A 0.1.1
  leader has no HostVolume RPC, so the test moves leadership first.
- Mixed state (0.1.2 servers, 0.1.1 clients): create is accepted and the
  volume is failed with no_eligible_node: plugin_unhealthy, no node.
- Client upgrades keep node IDs and allocs (raw_exec and exec) with no
  task restarts; then a mkdir volume is written and read back.
- 0.1.1 rejects client host_volumes_dir and host_volume_plugin_dir, so an
  operator must upgrade the binary before adding them (release note).
- Review MINOR fixed: DHV-T-703 moved from DHV-B-179 to DHV-B-003
  lifecycle (no volume crosses a client upgrade); alloc checks must hold
  for five consecutive polls; a comment narrowed to what is asserted.
- PATTERN: integration - an in-place binary swap (symlink plus agent
  restart) is the only upgrade that keeps a container's data dir and
  published port; recreating the container is not an upgrade.

## 2026-11-29 — Task 6.4a complete

- #120 (6.3b) merged. Owner chose to close all six release gaps rather
  than accept any as known gaps.
- New integration tests: CreatePlacement (constraint and pool placement,
  node_pool=3, constraint=3, 400 node_pool_mismatch), ClientRestartWithACL
  (acl.hcl dropped into /etc/wander on one client), NodeDownHoldsReplacement
  (sticky replacement waits on its node, placed back when it returns),
  WaitingWriterPlaced (single-node-single-writer). Unit tests for plugin
  health in create selection, a ready volume staying published when its
  plugin turns unhealthy, raw_exec refusing volume_mount, node GC keeping
  records and claims, capability pair matching and change following.
- Facts recorded: job placement never reads plugin health; a down node's
  volumes read unavailable (Wander's availability rule), where the
  observed reference kept them ready; the DHV-B-180 lifecycle facet now
  states that difference.
- Every new test was shown failing against a production mutation.
- PATTERN: contract - a planned test row cannot back an implemented
  facet; turn it into an implemented row pointing at one real test.

## 2026-12-01 — Tasks 6.4b and 6.4c complete

- Owner decision 2026-11-29: every facet of every contract row resolved
  before 0.1.2 (153 rows were open). Six batches, run two at a time:
  #122 claims, #123 HTTP operations, #124 plugins, #125 model and spec
  fields, #128 Go client, CLI and client config, #129 job fields and
  ACLs. All 209 rows and every facet resolved on main.
- The batches found two bugs, fixed in #130 with owner approval: a
  malformed node ID gave 500 (now 400 node_not_found); a minimum
  capacity without a maximum was refused (now no upper bound).
- The validator's own Python tests and the fixture ledger test assumed
  open rows; they now reopen a synthetic row in copies (#123).
- 6.4c: operator guide and migration runbook, TestRunbook_Rehearsal
  runs the runbook's files and commands verbatim, a dated provenance
  release review, and .changelog entries for every user-visible PR.
- Follow-ups R.1 to R.3 recorded in TASKS.md.
- PATTERN: contract - parallel batches on one JSON file conflict only in
  test rows; resolve by row ID against the merge base.
- PATTERN: process - merge, confirm the squash commit on origin/main,
  then delete the branch; never chain cleanup after a merge command.

## 2026-12-04 - Dynamic host volumes PRD closed

- Every task of the dynamic host volume PRD, including the verification
  follow-ups V.1 to V.20, is done; the fixes shipped in 0.1.5.
- The PRD moved to `prds/done/`; its phase tables moved to
  TASKS-archive.md. The contract validator reads the new path.

## Resume point

- The dynamic host volume PRD is done. Next: the backlog PRDs
  (block-device host volumes, workload identity with Vault, Wander 1.0).

## 2026-12-15 - Phase 7 planned: job `ui` block for 0.2.2

- Issue #241; US-005 moved to 0.2.2 in #242. Tasks 7.1 to 7.4 in TASKS.md.
- Owner decisions: GitHub Flavored Markdown through a sanitiser on the job
  page; caps of 64 KiB description, 20 links, 256-byte label, 2048-byte URL.
- Interface evidence: developer.hashicorp.com/nomad/docs/job-specification/ui
  (HCL names) and developer.hashicorp.com/nomad/api-docs/json-jobs (JSON keys
  `Ui`, `Description`, `Links`, `Label`, `Url`).
- Branch: feat/job-ui-block from main e060ed3524.

## 2026-12-15 - Task 7.1 complete: job ui server model

- Job.UI (*JobUIConfig, keys Ui/Description/Links/Label/Url) in
  nomad/structs/job_ui.go: nil-safe Copy, Validate with field-path errors
  (ui.description, ui.link, ui.link[i].label, ui.link[i].url; zero-based),
  caps, http/https only with a host. Job.Diff gains jobUIDiff (an edited link
  shows as one removed and one added Link). structs.generated.go regenerated.
- Job.Register: ui errors are returned as 400 before the admission
  controllers, because the generic validation hook reports errors as 500.
  The message is one line (errors joined with "; "). 503 gate at 0.2.2 in
  nomad/job_ui_gate.go beside the sticky-volume gate; fails closed.
- Advisor review MINOR, logged: no gate case for an empty non-nil ui block;
  TestJobDiff_UI asserts counts, not names or the job-level diff type;
  Validate checks ui before region. The raw multierror 400 text was fixed by
  the orchestrator before commit.
- The api package and HTTP conversion do not carry the block yet (task 7.2),
  so over HTTP the block is still dropped.
- PATTERN: tests - nomad package tests need bin/wander on PATH (make dev).
- PATTERN: rpc - Job.Validate errors reach HTTP as 500 through the
  validation hook; a field that must give 400 needs an explicit coded check.

## 2026-12-15 - Task 7.2 complete: ui block in job files, api and HTTP

- api/jobs.go: JobUIConfig, JobUILink and Job.UI with HCL tags; jobspec2
  needed no code change (it decodes the job body by hcl tags). Canonicalize
  left alone so a missing block stays nil and does not trip the 503 gate.
- command/agent: apiJobUIToStructs; a nil link entry is kept so the server
  returns 400 instead of the agent panicking. No struct-to-api job
  conversion exists.
- `wander job validate` on a file with a ui block now succeeds.
- Advisor review MINOR, logged: the HTTP tests check the handler's return
  value rather than the encoded response body and status; the reflection
  test fills only JobUILink; the api JSON test is a single case. The dead
  pointer-independence assertion was replaced by the orchestrator with a
  mutate-the-input check before commit.
- PATTERN: api - encoding/json decodes keys case-insensitively; test JSON
  key names on the encoded output, never by decoding.

## 2026-12-15 - Task 7.3 complete: ui block on the job page

- ui/markdown.Render: goldmark with GFM, no raw HTML, no heading ids or
  attribute syntax; then a bluemonday UGC policy limited to http, https and
  mailto, no relative URLs, rel nofollow noopener noreferrer. Returns a
  string, so no template.HTML conversion (gosec G203).
- ui/handlers projectJobUI drops links whose scheme is not http(s) as
  defence in depth. jobUIDescription is the only templ.Raw sink.
- The section renders on full page loads; tab partials do not repeat the
  header.
- New modules recorded in docs/licenses: goldmark (MIT), bluemonday
  (BSD-3-Clause), aymerick/douceur (MIT), gorilla/css (BSD-3-Clause).
- Advisor review MINOR. Fixed before commit by the orchestrator: the
  DetailContent doc comment was displaced; the template test now includes a
  javascript: Markdown link, and bypassing the sanitiser in the generated
  file makes it fail. Logged, not fixed: no test pins that tab partials omit
  the ui section.
- PATTERN: tests - goldmark already drops raw HTML, so a script-tag case does
  not prove the sanitiser runs; use a javascript: Markdown link.

## 2026-12-15 - Task 7.4: job ui block merged
- #245 merged to main as ec149c7601; backport #246 merged to release/0.2.x as 56e2c68127.
- Ships in 0.2.2, the first release through the signed macOS flow.

## 2026-12-18 — 15.1 Serve or redirect the baseline URLs: /ui/csi, /ui/jobs/{id}@{ns}/{group}, /ui/jobs/{id}@{ns}/dispatch, /ui/variables/var/* and /ui/variables/path/* — DONE

- #275

## 2026-12-18 — 15.2 Show service health-check status on the allocation page — DONE

- #274

## 2026-12-18 — 15.4 Add Exec to the job and task-group pages — DONE

- #278

## 2026-12-18 — 15.5 List child jobs on periodic and parameterized parent jobs, and link a child to its parent — DONE

- #277

## 2026-12-18 — 15.6 Chart host CPU and memory over time on the client page — DONE

- #280

## 2026-12-19 — 15.3 Serve the task URLs and show task volume mounts — DONE

- #281

## 2026-12-19 — 16.1 Warn about unknown job fields on register: the HCL parser passes unknown blocks and attributes through, register returns Warnings with their paths, job run and plan print them and exit 0, an agent option turns them into a 400 — DONE

- #286

## 2026-12-19 — 16.2 wander operator migrate export and keygen: read namespaces, node pools, ACL policies and roles, variables, host volume registrations and jobs (with submission source) through the source's HTTP API into one age-encrypted file with a manifest; list tokens without IDs — DONE

- #285

## 2026-12-19 — 16.3 wander operator migrate push: decrypt and verify, create objects in dependency order, register jobs only with -job or -jobs all, -dry-run, idempotent rerun, print the tokens to create — DONE

- #287

## 2026-12-19 — 16.4 Operations guide for moving a cluster with export and push, and an end-to-end test from export to push against two dev agents — DONE

- #288

## 2026-12-20 — 17.1 Shared CLI helper for the displayed Wander version (server member tag and node stub, unknown fallback); export the wander_version tag name from a light package so command, ui and nomad share it (US-004) — DONE

- Exported version.WanderVersionTag and version.UnknownWanderVersion; nomad, ui share them; command/wander_version.go adds memberWanderVersion and nodeStubWanderVersion with table tests. Advisor review MINOR (test literals, nil-tag cases outside the table).

## 2026-12-20 — 17.2 server members: replace the Build column with Wander Version in default and -verbose output; raw build tag stays in Tags; -json/-t unchanged (US-001) — DONE

- server members default and -verbose show Wander Version via memberWanderVersion; build tag stays in Tags. Review PASS.

## 2026-12-20 — 17.3 node status: Wander Version column in -verbose list and Wander release wherever a version is labelled; attribute listing unchanged (US-002) — DONE

- node status -verbose list shows Wander Version via nodeStubWanderVersion; list header and row extracted for tests; single-node view had no version label. Worker built in a stale worktree; tests run by the orchestrator on the branch.
- PATTERN: workflow - isolated worktrees are cut from main, not the feature branch HEAD; tell workers to fast-forward to the branch first or apply and test patches on the branch

## 2026-12-20 — 17.4 operator debug: label servers with the Wander release; raw member list unchanged (US-003) — DONE

- operator debug displays no agent version; getNomadVersion renamed getCompatibilityVersion with why-comment and a test pinning that the pprof Nomad-range gate ignores wander_version. US-003 display criterion met vacuously. Review MINOR.

## 2026-12-20 — 17.5 Docs and help text (compatibility-boundary, CLI help, site examples), AGENTS.md gate rule, and deprecation plus breaking-change release notes (US-005, US-006, US-007) — DONE

- compatibility-boundary.md section on the two versions, AGENTS.md gate rule, runbook upgrade notes, .changelog/304.txt breaking-change plus deprecation. Docs task done by the orchestrator; no help text named the old columns.

## 2026-12-20 — 15.7 Show deployment history and update settings — DONE

- Deployment allocation health table, per-group update strategy on job and task group pages, active-deployment link on job page; PR #306; advisor plan REVISE (use partials), code review MINOR (scoped link and status coverage tests added by orchestrator)
- PATTERN: ui - markup goes in the partials, not the page wrappers, so it survives HTMX navigation
- PATTERN: ui - side reads that can fail degrade only their own section with a warning log, as getJobOverview does
- PATTERN: tests - ScopedURL adds namespace=default and region=global when unscoped; assert the full href

## Sweep: Phase 15 (2026-12-20)

Comments: no task or phase references left. Two pre-existing blocks compressed
(router wrapMiddleware chain, which omitted SelectionMiddleware; LogsTabContent
doc comment), committed to PR #306.

Invariants: swept 21: 18 guarded, 2 confirmed unguarded, 1 refuted, 0 could-not-break.
- exec-tab-forbidden-without-alloc-exec (medium): removing the alloc-exec case in
  authorizeAllocationTab (ui/handlers/allocations.go) serves the exec terminal page
  to a token without alloc-exec; no test notices. The WebSocket and API still refuse
  the exec. The logs (read-logs) and files (read-fs) tab denials are untested too.
- task-specs-from-allocation-group-only (medium): dropping the TaskGroup match in
  allocationTaskSpecs (ui/handlers/allocation_tasks.go) shows another group's volume
  mounts for a same-named task; every fixture has one group.
- Refuted: redirect-target-local-ui-prefix; every redirectToUIPath caller builds
  the target from a fixed /ui/ literal, so the guard is defence in depth only.

## 2026-12-20 — 18.1 Test that the allocation exec, logs and files tabs refuse a token without alloc-exec, read-logs or read-fs — DONE

- PR #310. Exec and files tabs (incl. files sub-route and legacy /fs routes) covered through the router with ACLs on; mutation-proved via overlay. Advisor REVISE: logs dropped from scope, because the logs case in authorizeAllocationTab is unreachable and AllocationLogsHandler has no read-logs check (UI gap, API still enforces). Review MINOR.
- PATTERN: tests - through the router with real ACLs, use a distinct token secret per case and clear getTokenCache, and assert the 403 does not name read-job so the tab gate, not the earlier check, fired

## 2026-12-20 — 18.2 Test that task volume mounts come from the allocation's own task group — DONE

- PR #310. Three groups each with task app; allocation in the middle group, so first-match and last-match mutations both fail. Review PASS.
- PATTERN: tests - put the target in the middle of three when testing a lookup, so first-match and last-wins bugs both fail

## 2026-12-20 — 19.1 Sort Wander versions by version order, not text order, in the UI — DONE

- PR #309. Shared compareWanderVersions (go-version) for clients, servers and topology sorts and filters; unknown last both ways. Review MINOR: handler tests call the sort functions rather than asserting rendered HTML.

## 2026-12-20 — 19.2 Update the breadcrumbs, title and sidebar when an htmx navigation lands on an error page — DONE

- PR #309. Error navigations swap via X-Wander-Navigation-Error plus one htmx:beforeSwap listener. Review MINOR; orchestrator fixed: GET-only navigation (form posts no longer push their URL), breadcrumb assertions scoped to the trail, SidebarSectionFor test. Open: 41 plain http.NotFound sites do not get the chrome. Playwright error-navigation test first runs in CI.
- PATTERN: ui - htmx does not swap 4xx/5xx; let the server mark swappable error responses with a header and opt in with one global htmx:beforeSwap listener

## 2026-12-20 — 19.3 Make the Jobs and Allocations tables fit at 1440 px with long job names — DONE

- PR #309. Removed fixed table min-widths, truncated name cells with title and full accessible name, wrapped datacenter and detail lines. Playwright overflow test failed before (1196 vs 1072 px) and passes after. Review MINOR.
- PATTERN: ui - put max-w plus truncate on an element inside the td; nowrap td cells ignore a width set on the td

## 2026-12-20 — 19.4 Make wander operator api read stdin only for POST, PUT and PATCH — DONE

- PR #308. stdin read only for POST, PUT, PATCH; method upper-cased; breaking-change note. Review PASS. gosec run from the main checkout: 0 findings, 0 load errors.
- PATTERN: tooling - workflow worktrees under .claude/worktrees make ci/gosec.sh report load errors in the main checkout; remove them before the gate

## 2026-12-20 — 20.1 Refuse the allocation logs tab and log stream to tokens without read-logs — DONE

- PR #311. Shared authorizeAllocationTab on *Handler; logs handler gates before SSE setup. Mutation-proved. Review MINOR: another inline token/policy fake backend (candidate shared test helper); request-namespace and missing read-job check noted as known limits.
- PATTERN: ui - gate streaming handlers before query parsing and SSE setup, so a refusal never writes event-stream headers

## 2026-12-20 — 21.1 Reproduce and fix the agent hanging in server shutdown when the server stepped down as leader shortly before SIGINT: a test where a server loses leadership and Shutdown must return within a bounded time, find the blocked call (suspect raft.Shutdown waiting on raft's main loop, or leadership revocation), fix it — DONE

- PR #313. Split: fixed a real deadlock in consulACLsAPI.Stop (lock + unbuffered send; overlay revert proof, stuck frame bgRevokeLock.Lock). Field hang NOT reproduced; unlikely cause. Root cause moved to phase 22. Review MINOR.
- PATTERN: Worker reported PARTIAL honestly instead of claiming the field hang fixed

## 2026-12-20 — 21.2 Bound agent shutdown: if client and server shutdown exceed a time limit, log a goroutine dump and exit non-zero instead of waiting for the service manager to kill the process — DONE

- PR #314. shutdown_timeout (default 60s): on expiry logs, writes pprof goroutine dump to stderr, exits 1, skips HTTP shutdown. Runbook section. Review MINOR (doc comment and import grouping fixed by orchestrator; Run exit-code wiring untested).

## 2026-12-20 — 22.1 Reproduce the agent hanging in shutdown after the server stepped down as leader, through Agent.Shutdown with a co-located client and a running template that reads a Nomad variable; check vault.Stop (tomb.Wait) and raft.Shutdown waiting on runFSM with an FSM apply blocked; capture the stuck stack and fix the cause — DONE

- Added to PR #313. Reproduced a real unbounded wait: raft.Shutdown waits on a leader replication goroutine blocked reading from a peer that accepted and never answered; RaftLayer.Dial TLS handshake had no deadline. RaftLayer now tracks and closes all Raft conns on Close; handshake bounded by dial timeout. Forced-condition reproduction; field cause plausible (peer was restarting) but unconfirmed. Review MINOR.

## 2026-12-21 — 23.1 Global search: link allocation results by allocation ID (the fuzzy match ID is the allocation name; the ID is in Scope[1]) and link task results to the task page, not the task group page — DONE

- PR #316. Alloc results link by Scope[1]; tasks keep group link (no alloc in scope; 1.6.5 shows no task results). Review MINOR.

## 2026-12-21 — 23.3 Show allocation and task times in one time zone: the task card shows UTC while Recent Events and the events list show local time, so events look out of order — DONE

- PR #318. Task StartedAt/FinishedAt and file ModTime converted to local like all other server-formatted times. Follow-ups: host volume detail (UTC with MST suffix) and deployments.go JSON timestamp.

## 2026-12-21 — 23.5 Show service health-check status on the services list, service detail and the job Services tab (allocation page already has it) — DONE

- PR #319. Health roll-up on service detail and job Services tab; per-row htmx fragment on list; shared fetchAllocationChecks and badge; fragment answers 200 on errors. Registration table alloc/job/client links still unscoped (pre-existing).

## 2026-12-21 — 23.6 Redirect /ui/optimize to /ui/jobs as Nomad 1.6.5 OSS does, and make the access-control pages say ACLs are disabled instead of asking for a management token when ACLs are off — DONE

- PR #317. /ui/optimize 302 to /ui/jobs with ns/region; access control shows ACL-disabled notice (200, writes 409).

## 2026-12-21 — 23.2 Missing resources render the styled not-found page: unknown /ui/ paths, server detail, variable detail, an allocation with a short or invalid ID, and an unknown task group; convert the remaining plain http.NotFound navigation sites — DONE

- PR #320. Styled 404 for unknown paths, servers, variables, allocations (non-UUID IDs), task groups; real upstream failures render cluster-unavailable. 46 subtests fail on main. Review MINOR: malformed alloc ID detected by matching the server's error text.

## 2026-12-21 — 23.4 Back after reloading the standalone not-found page must restore the previous page instead of leaving the 404 on screen — DONE

- PR #321. Standalone error pages have no htmx; popstate reload script. Reproduced in a browser on main and fixed on the branch; release smoke test added. Review MINOR.

## 2026-12-21 — 23.7 Cosmetic: service tags overflow on services pages and job Services tab, deployment Progress column clipped, allocation live services address clipped, long file names in the files tree indistinguishable, log footer line count wrong, two clear icons in the search box, no padding on the in-shell error panel — DONE

- PR #322. Items a-g; log line count test fails on main (3). Tags use wrap-anywhere after review. (b),(c) visual only. Review MINOR.

## 2026-12-21 — 23.8 Update docs/plans/ui-route-parity-matrix.md and docs/plans/ui-feature-status.md for the phase 15 to 23 work — DONE

- PR #323. Matrix rows moved to Ready: job overview, deployment status, task detail, job/task-group exec. Open gaps listed: host volume UTC times, unscoped registration links, search parity doc.

## 2026-12-22 — 24.1 Client template block keeps the function denylist: honour function_blacklist, apply wait_bounds set alone — DONE

- PR #329. Unset function_denylist inherited from the earlier source; function_blacklist translated per file; bounds-only block changes only the bounds; invalid bounds warned and dropped. Ready patch rewritten after plan review (three faults). Review MINOR, one fix round.
- PATTERN: config merge - a nested block that replaces the built-in one whole drops security defaults; inherit unset security fields in the merge and translate legacy keys per file before merging
- PATTERN: tests - must.Eq does not tell a nil slice from an empty one; assert nil-ness separately where unset and empty differ
- PATTERN: tests - when a block that used to be ignored starts to take effect, test it on top of an earlier valid block as well as on the defaults

## 2026-12-22 — 24.2 Reload applies rpc_upgrade_mode; reload logs the TLS options it did not apply; docs say those need a restart — DONE

- PR #330. Servers rebuild the RPC listener for an rpc_upgrade_mode change when tls.rpc is on; clients do not. Reload warns about restart-only TLS options not in effect; refused Raft peer certificate is logged; runbook section added. Ready patch not used (would drop client connections). Review MINOR, one fix round.
- PATTERN: config reload - compare a requested setting with the configuration each listener was built from, not the stored agent configuration, which can run ahead of what is in effect
- PATTERN: tests - a test that builds the struct under test by hand does not cover the production wiring of a new field; add one check through the real constructor
- PATTERN: tests - tests that close and rebind a listener on the same port must not run in parallel with other agents

## 2026-12-22 — 24.3 Start-up warnings: both names of a client option set (warn, never refuse), web UI under required client certificates, ignored audit block — DONE

- PR #333. Start-up warnings from NewAgent only: both names of a client option, web UI client TLS under tls.http (environment-supplied settings checked, certificate verified locally), ignored audit block. Refusing patch not used. Review MINOR, one fix round (Windows network lookup, empty advertise host, last docker plugin block).
- PATTERN: tls - x509.Verify with an empty DNSName skips the host check while a TLS client refuses an empty ServerName; code that simulates a client handshake must handle the empty name itself
- PATTERN: tls - x509.Verify with nil Roots is not network-free on Windows; do not call it at start-up there
- PATTERN: tests - helper/testlog.Buffer is the existing thread-safe log sink

## 2026-12-22 — 24.4 Keyring.List always requires a management token; start-up warning and operator docs for ACLs without a gossip key or server certificate checks — DONE

- PR #334. Keyring.List uses the management check of Rotate/Update/Delete; Get and replication unchanged; two-server replication test under ACLs. warnUnverifiedServers at start-up (two messages plus gossip-key line). Runbook: Protect the server ports, with TLS enablement order and gossip key introduction (from code, not rehearsed). Review MINOR, one fix round.
- PATTERN: security - validateTLSCertificateLevel returns nil for in-process calls, non-TLS connections and verify_server_hostname off, so checking the ACL only when the certificate check fails skips authorisation; audit other endpoints with that shape
- PATTERN: tests - WaitForLeader does not mean the keyring is ready; wait for the first root key before reading keys
- PATTERN: operations - rpc_upgrade_mode relaxes what a server accepts, not what it dials; upgraded followers cannot forward to a plaintext leader
- PATTERN: docs - text that tells operators to turn on a TLS option must give the rollout order and what each certificate must contain

## 2026-12-23 — 24.5 /v1 refuses cross-site state-changing requests; restart and garbage-collect check the HTTP method; runbook corrected — DONE

- PR #337. net/http.CrossOriginProtection in front of the mux of both HTTP servers (not /ui/, /api/); option http_api_cors_allowed_origins validated in IsValidConfig; client GC routes keep GET with the check applied, refuse other methods; alloc restart PUT/POST only; /v1/var/ preflight grants writes to listed origins only; api GC calls use PUT and no longer decode an empty body. Review MINOR, one fix round.
- PATTERN: security - to exempt paths from a middleware in front of a ServeMux, decide on the pattern mux.Handler returns, not a prefix of URL.Path
- PATTERN: security - Sec-Fetch-Site is absent on plain-HTTP non-localhost targets, so a header check cannot protect a state-changing GET there
- PATTERN: tests - a fake HTTP server in an api client test must compress like the agent; an empty compressed 200 is not zero-length
- PATTERN: config - put validation of a new option in IsValidConfig so config validate, start-up and reload agree; a new top-level key breaks rollback to a release that rejects unknown keys
- PATTERN: ci - a failing npm audit check on a branch usually means main already has the lockfile fix; merge main in

## 2026-12-23 — 24.7 List filters evaluate against redacted objects: nodes, allocations, jobs, CSI volumes — DONE

- PR #340 merged 710e45f840: named sensitive fields hidden from list-only filter tokens, 400 naming the field
- PATTERN: security/filtering - tag the field and test for the identical error; a tag on a shared struct applies to every parent; separate tag names keep Raft-applied evaluators unchanged; reflection allowlist test guards new fields

## 2026-12-23 — 24.6 Optional Host header allowlist for the agent HTTP listener — DONE

- PR #354 merged b121aea6c0: opt-in http_allowed_hosts, 421 for unknown Host
- PATTERN: security - when validated config and implied names feed one lookup table both need the same canonical form; bound every echoed request value including the method; a negative test for a normalisation rule must use input that would pass without the rule

## 2026-12-23 — 26.2 List filters: service tags, tagged addresses and check paths are hidden from list-only tokens — DONE

- PR #356 merged 5df6cc2a33: filter_list tags on service addresses, tags, tagged addresses, check paths, gRPC service, sidecar tags, expose paths, gateway bind address. Known limit accepted by owner: generated expose-check port label lets a list-only token confirm a guessed check path. Follow-up: hide ui link URLs, ingress hosts, linked-service SNI, check TLS server name; record the limit in docs
- PATTERN: security - before hiding a field from list-only filters, check the list response (JobListStub) does not already return it; hiding a field does not hide values derived from it
- 2026-12-23 26.2 follow-up: PR #358 merged 80f11896e6. filter_list on JobUILink.URL, ConsulIngressService.Hosts, ConsulLinkedService.SNI, ServiceCheck.TLSServerName; runbook section on list filters records the port-label limit.

## 2026-12-24 — 26.1 Server RPC: an evaluation handed to a scheduler worker carries no more than that caller needs — DONE

- PR #360 merged 48e25b66dd: remote Eval.Dequeue serves builtin schedulers only and blanks LeaderACL in the reply; core evaluations run on a leader-only worker started at the end of establishLeadership; Create/Update/Reblock strip a caller-supplied LeaderACL. Closed only once every server is upgraded. Related: PR #361 merged 7ba531b79f turns off pipelined Raft replication (shutdown hang)
- PATTERN: concurrency - start a leadership goroutine last in establishLeadership and check with -race; an earlier start raced on a channel the leader set up later
- PATTERN: testing - compare full-package failures against a git archive HEAD copy before blaming the change
- PATTERN: testing - two-server test clusters on 50 ms Raft timings lose leadership under load; use three servers or retry

## 2026-12-24 — 27.1 Server: a write to the Raft log carries no caller credential — DONE

- PR #364 merged 9699d9b5a7: raftApplyFuture encodes a copy of the request with AuthToken blank; cancelCancelableEvals drops LeaderACL. Drain updates keep their token (the FSM resolves it) and move to their own task. Left for later: Alloc.UpdateDesiredTransition writes caller-supplied evals unfiltered; operator raft logs prints whole entries; no guard for request types that nest requests in a slice
- PATTERN: security - request structs carry the caller's credential into anything that serialises them whole; strip it at the single Raft chokepoint and verify by scanning log bytes
- PATTERN: testing - broker tests that dequeue by hand should use an evaluation type no worker handles; NumSchedulers = 0 does not stop dequeues
- PATTERN: process - a Plan agent ran git log --all despite the clean-room rule; state the ban on git log --all in every subagent brief, planners included

## 2026-12-25 — 28.1 Server: a node drain update is recorded in the Raft log without the caller's credential, and still records who started the drain — DONE

- PR #365 merged 54b6346d8c: NodeUpdateDrainRequest.AccessorID set by the leader, caller value discarded, token stripped when the accessor is set; FSM reads the token if present, else the accessor. Writing gated on Wander 0.3.1 (owner decision 2026-12-25) because the gate ignores -dev suffixes; 0.3.0 ships the reader only. Must stay merged before version.go moves to 0.3.1-dev
- PATTERN: compatibility - version gates drop prerelease suffixes, so a format change made during X-dev must gate on the next version and ship its reader in X
- PATTERN: testing - test servers advertise 0.3.0-dev; open a higher gate with advertiseWanderVersion

## 2026-12-25 — 24.8 Wildcard namespace authorisation in the event stream and search — DONE

- PR #366 merged e8d8babd73. Wildcard-namespace event stream, prefix search and variable search now filter per object namespace; no new refusals.
- PATTERN: authz - AllowNsOp("*") means any namespace, so every wildcard pre-flight needs a per-object check before limits are applied
- PATTERN: authz - get-by-ID endpoints must check the object's namespace, not the request's
- PATTERN: testing - MsgTypeTestSetup writes publish no events; event tests need a real message type

## 2026-12-25 — 24.9 Namespace checks in CSI register and create, scaling policy read, service registration read — DONE

- PR #367 merged 7e82300d62. CSI register/create check each volume's namespace; scaling policy read checks the holding job's namespace; workload identities read services in their own namespace only (owner decision, breaking-change note).
- PATTERN: authz - a namespace stored on an object can be wrong (scaling policy target comes from the job body, not the query namespace); derive it from the owning job
- PATTERN: ci - the semgrep rule rpc-potentially-unauthenticated needs ResolveACL or ResolveClientOrACL in the endpoint body after forward; do not move it into a helper
- PATTERN: compat - HTTP API defaults the namespace to default, so own-namespace rules for workload identities bite tasks that omit ?namespace=

## 2026-12-26 — 24.10 /v1/jobs/parse bounds nesting depth and input size — DONE

- PR #368 merged b2f059dc14 (server hardening batch). /v1/jobs/parse capped at 4 MiB and 10,000 nesting levels. Evaluation cost is still unbounded.

## 2026-12-26 — 24.11 Node.UpdateStatus checks the node secret; no node connection without a session; recover on the streaming RPC path; three handlers return after failed authentication — DONE

- PR #368 merged b2f059dc14 (server hardening batch). Node connection cached only with the node secret; no-session and panic paths fixed. A status update without the secret is still accepted with a warning (owner decision pending).

## 2026-12-26 — 25.9 ACL state: workload-identity policy match, auth-method updates, event subscriptions on role or token change, ACL check before admission validators — DONE

- PR #368 merged b2f059dc14 (server hardening batch).

## 2026-12-26 — 25.12 Legacy RPC connection modes off by default behind limits.rpc_legacy_modes, after the regression suite runs with and without the patch on a local dev agent — DONE

- PR #368 merged b2f059dc14 (server hardening batch). limits.rpc_legacy_modes, refused by default; rolling upgrade from 0.1.1 passed.

## 2026-12-26 — 27.2 Core scheduler: the variable re-encryption follow-up evaluation is accepted and run — DONE

- PR #368 merged b2f059dc14 (server hardening batch).

## 2026-12-26 — 27.3 Server RPC: a core evaluation is accepted only from the leader itself — DONE

- PR #368 merged b2f059dc14 (server hardening batch).

## 2026-12-26 — 28.2 Server: evaluations supplied to Alloc.UpdateDesiredTransition are stored without a caller-supplied leader token; operator raft logs redacts credentials — DONE

- PR #368 merged b2f059dc14 (server hardening batch). operator raft logs redacted; raft state and snapshot state left unredacted on purpose (no removal of functionality).
- PATTERN: testing - make integration-upgrade-test cannot cross-compile on macOS; build pkg/integration/wander in Docker (needs ui/static/css/output.css), run integration/upgrade/fetch-release.sh, then go test -tags 'integration upgrade' -run '^TestUpgrade' in integration/
- PATTERN: review - new files written by workers carried a HashiCorp copyright header; new files need the Open Wander header
- PATTERN: review - .gitignore pattern 'consul' hides new files under command/agent/consul; add them with git add -f

## 2026-12-26 — 25.1 Escape IDs in htmx URLs, response headers and the exec WebSocket URL — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.2 UI validates and escapes IDs before building internal API URLs — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.3 Task-written files and API errors are served with safe content types — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.4 UI stream and exec WebSocket: goroutine and connection leaks, write lock, frame limits — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.5 Size and resource limits: request bodies, pre-auth exec handshake, group count, file preview, task API server, trace profile, UI token cache, UI connection quota — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.6 Secrets and internals in agent responses and logs — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.7 Allocation directory: symlink races and case folding — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.8 Consul service client: one bad ID no longer stops sync, path escaping, sidecar-suffix deregistration — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.10 Smaller items: host volume register path, nil gateway bind address, -dev-connect bind, token cookie scope, policy edit with empty rules, preview highlighter, htmx history cache — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.11 Opt-in cross-origin allowlist http_api_cors_allowed_origins; today's grant stays the default — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-26 — 25.13 Docs only: bind-address help text and comment, join without a token, boolean merge across configuration sources, packaged default as a documented risk — DONE

- Merged in #369 (da511ae2f8) with the rest of phase 25; leftovers recorded in the private defects PRD

## 2026-12-31 — 0.4.0 scope

- External admission controllers (#192, pull requests #391 to #402) move to 0.5.0; their author is moving them
- The version check clean-up moves from 0.4.0 to 0.9.0
- Bug fixes and the mixed-version upgrade test from 0.3.2 merged in #408 (4cf76a8b7e)
- System and sysbatch jobs run through the generic scheduler, merged in #406 (dec75aa89f); system job deployments (#293) build on it
