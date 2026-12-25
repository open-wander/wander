# Norman Tasks

Task status lives only in this file and `TASKS-archive.md`. All implementation
must follow the clean-room and private-data rules in the linked PRD and
`docs/plans/license-safe-parity-method.md`.

## Phase 1: Clean-room foundation — 6 tasks completed 2026-11-15 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 2: Client and plugins — 6 tasks completed 2026-11-19 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 3: Scheduling and claims — 7 tasks completed 2026-11-22 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 8: Phase 3 follow-up: Owner decisions of 2026-11-22 — 3 tasks completed 2026-11-22 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 4: Server lifecycle and public APIs — 18 tasks completed 2026-11-28 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 5: Operator interfaces — 4 tasks completed 2026-11-28 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 6: Hardening and release — 4 tasks completed 2026-12-01 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 10: Follow-up: block-device host volumes

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| B.1 | Write a PRD for block-device dynamic host volumes | [prd-block-device-host-volumes.md](backlog/prd-block-device-host-volumes.md) | DONE (2026-12-03) | PRD merged in #138. Owner decision 2026-11-29: Wander keeps rejecting `block-device` at job validation for now (DHV-B-174); block-device support is a roadmap item. Scope: plugins that create and attach block devices, raw device mounts in the drivers, scheduler support for the attachment mode. Whether it lands before or after 1.0 is open question 8 of the 1.0 PRD |

## Phase 11: Follow-up: found during the release gate

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| R.1 | Investigate `wander alloc exec` failing with "plugin is shut down" after a client agent restart | — | DONE (2026-12-02) | Fixed in #142: the executor process sends its log output to its own file before the plugin handshake, so it no longer dies when the agent that started it exits. Seen while writing the runbook rehearsal on the integration cluster (2026-12-01): exec into an allocation that kept running across a client restart fails; allocations themselves are reattached (TestUpgrade_Rolling). Not investigated; check whether 1.6.5 behaves the same before treating it as a Wander bug |
| R.2 | Refuse malformed node IDs in orphan lookups | — | DONE (2026-12-02) | Fixed in #137: a non-UUID node ID is treated as an unknown node. `orphanNode` checks only the length of a node ID, so a 36-character non-hex ID still reaches the UUID index (same class as the #130 fix) |
| R.3 | Decide whether Job.Plan and Job.Validate should check volume mount ACLs | — | DONE (2026-12-02) | Owner decision: check in both. #139 applies the Register check to Plan and Validate (breaking change in the changelog). Inherited from 1.6.5: only Job.Register checks mount-readonly and mount-readwrite (recorded in the contract, #129) |

## Phase 12: Follow-up: UI write protection

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| U.1 | Protect the existing UI write forms against cross-site requests | — | DONE (2026-12-02) | Fixed in #140: every UI write route refuses cross-site requests through `CrossSiteWriteMiddleware`. Found in the 5.4 review (2026-11-28). The UI has no CSRF token. The variables, jobs and ACL forms rely on the SameSite=Strict token cookie, which protects nothing when ACLs are disabled and no token is needed. Apply the host volume rule (refuse Sec-Fetch-Site cross-site; accept htmx, same-origin or an Origin naming this host) to every POST, PUT and DELETE route, with tests through the router |

## Phase 13: Follow-up: gosec cleanup (after dynamic host volumes)

Owner decision 2026-11-28: CI fails on gosec findings on changed lines (`ci/check_gosec_changed.py` in the security job); the existing findings are cleaned up as a separate job once dynamic host volumes are done. Counts are from main at 2768122d01 over tracked Go files, attributed with `git blame` against the `v1.6.5` tag.

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| G.1 | Resolve gosec findings on Wander-written lines | — | DONE (2026-12-02) | Fixed in #141. 42 findings (2 HIGH, 10 MEDIUM, 30 LOW). Dynamic host volume lines first (client/hostvolume/builtin.go G301 and G104, client/hostvolume/plugin.go G204, nomad/fsm.go G104 x4), before the release that ships dynamic host volumes. Fix real issues; mark a confirmed false positive with `#nosec <rule> -- <reason>` |
| G.2 | Triage gosec findings in inherited Nomad 1.6.5 code | — | DONE (2026-12-03) | Owner decision: everything, then gate the whole repository. Findings resolved or suppressed with a reason in #143 to #146; the whole-repository gate `ci/gosec.sh` replaced the changed-lines gate in #154. 838 findings (171 HIGH, 189 MEDIUM, 478 LOW). HIGH and MEDIUM first; most G115, G304 and G101 hits are expected false positives. Then gate the whole repository instead of changed lines only |

## Phase 14: Follow-up: security fixes

Owner decision 2026-12-02: private repository security advisories, published after the patched release is out.

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| S.1 | Refuse a client node secret as an ACL token on server endpoints | — | DONE (2026-12-01) | Fixed in 2768122d01, released in 0.1.2, GHSA-5pv7-663p-fvqj |
| S.2 | Keep migrated allocation data inside the allocation directory | — | DONE (2026-12-02) | Fixed in #147, released in 0.1.3, GHSA-28f6-56rw-9g28 |
| S.3 | Keep the Docker driver `load` archive inside the task `local` directory | — | DONE (2026-12-02) | Owner decision: refuse paths outside `local/`. Fixed in #148, released in 0.1.3, GHSA-4qgx-ffcx-fjgr |
| S.4 | Refuse a token with a non-string key ID header instead of stopping the server | — | DONE (2026-12-03) | Found in the #153 review, inherited from 1.6.5. Fixed in #156, backported in #157, released in 0.1.4, GHSA-4gq7-wp5h-hv75 |
| D.1 | Update moby/moby/v2 and docker/cli past their reported vulnerabilities | — | DONE (2026-12-03) | #152, on main for 0.2.0. Not reachable from Wander code, so not in 0.1.3 |

## Phase 9: Follow-up: dynamic host volume verification — 20 tasks completed 2026-12-03 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 7: Job `ui` block (0.2.2)

US-005 of the 1.0 PRD, issue #241. Owner decisions 2026-12-15: ship in 0.2.2;
render the description as GitHub Flavored Markdown through a sanitiser; cap
the block's size on register. Interface evidence (field names and JSON keys
only): the public `ui` job specification and JSON jobs pages.

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| 7.1 | Server model, validation, caps and version gate for the job `ui` block | [prd-wander-1.0.md](backlog/prd-wander-1.0.md) | DONE (2026-12-15) | Job.UI (`Ui`, `Description`, `Links`, `Label`, `Url`) with Copy, Validate, Diff and codec; 400 pre-check in Job.Register with a one-line message naming the field; 503 gate at 0.2.2 in nomad/job_ui_gate.go; docs/compatibility/job-ui-block-provenance.md. Review MINOR |
| 7.2 | Job file parser, `api` package and conversion for the `ui` block | [prd-wander-1.0.md](backlog/prd-wander-1.0.md) | DONE (2026-12-15) | api.Job.UI (`hcl:"ui,block"`, JSON `Ui`; link URL JSON `Url`), parsed by jobspec2 through the hcl tags; ApiJobToStructJob converts it without sharing pointers; HTTP register then GET round trip; `javascript:` URL refused with 400 naming `ui.link[0].url`. Review MINOR |
| 7.3 | Show the description as sanitised Markdown and the links on the job page | [prd-wander-1.0.md](backlog/prd-wander-1.0.md) | DONE (2026-12-15) | ui/markdown: goldmark v1.8.7 (GFM, no raw HTML) then bluemonday v1.0.27 (http, https, mailto only; no relative URLs; rel nofollow noopener noreferrer). Header card shows the description and links on full page renders; licences recorded in docs/licenses. Review MINOR |
| 7.4 | Changelog, pull request and backport to release/0.2.x | [prd-wander-1.0.md](backlog/prd-wander-1.0.md) | DONE | 2026-12-15; #245 (ec149c7601), backport #246 (56e2c68127) |

## Phase 15: UI parity gaps (0.3.0) — 7 tasks completed 2026-12-20 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 16: Migration tools (0.3.0) — 4 tasks completed 2026-12-19 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 17: Wander version display (0.3.0) — 5 tasks completed 2026-12-20 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 18: UI test gaps from the phase 15 sweep — 2 tasks completed 2026-12-20 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 19: Follow-ups: UI polish and operator api stdin (0.3.0) — 4 tasks completed 2026-12-20 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 20: Follow-up: logs tab read-logs check (0.3.0) — 1 task completed 2026-12-20 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 21: Server shutdown hang after losing leadership (0.3.0) — 2 tasks completed 2026-12-20 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 22: Reproduce the ex-leader shutdown hang (0.3.0) — 1 task completed 2026-12-20 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 23: UI fixes from the live cluster check (0.3.0) — 8 tasks completed 2026-12-21 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 24: Security fixes: HIGH findings and ready patches (0.3.0)

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| 24.1 | Client template block keeps the function denylist: honour function_blacklist, apply wait_bounds set alone |  | DONE (2026-12-22) | PR #329. Unset function_denylist inherited from the earlier source; function_blacklist translated per file; bounds-only block changes only the bounds; invalid bounds warned and dropped. Ready patch rewritten after plan review (three faults). Review MINOR, one fix round. |
| 24.2 | Reload applies rpc_upgrade_mode; reload logs the TLS options it did not apply; docs say those need a restart |  | DONE (2026-12-22) | PR #330. Servers rebuild the RPC listener for an rpc_upgrade_mode change when tls.rpc is on; clients do not. Reload warns about restart-only TLS options not in effect; refused Raft peer certificate is logged; runbook section added. Ready patch not used (would drop client connections). Review MINOR, one fix round. |
| 24.3 | Start-up warnings: both names of a client option set (warn, never refuse), web UI under required client certificates, ignored audit block |  | DONE (2026-12-22) | PR #333. Start-up warnings from NewAgent only: both names of a client option, web UI client TLS under tls.http (environment-supplied settings checked, certificate verified locally), ignored audit block. Refusing patch not used. Review MINOR, one fix round (Windows network lookup, empty advertise host, last docker plugin block). |
| 24.4 | Keyring.List always requires a management token; start-up warning and operator docs for ACLs without a gossip key or server certificate checks |  | DONE (2026-12-22) | PR #334. Keyring.List uses the management check of Rotate/Update/Delete; Get and replication unchanged; two-server replication test under ACLs. warnUnverifiedServers at start-up (two messages plus gossip-key line). Runbook: Protect the server ports, with TLS enablement order and gossip key introduction (from code, not rehearsed). Review MINOR, one fix round. |
| 24.5 | /v1 refuses cross-site state-changing requests; restart and garbage-collect check the HTTP method; runbook corrected |  | DONE (2026-12-23) | PR #337. net/http.CrossOriginProtection in front of the mux of both HTTP servers (not /ui/, /api/); option http_api_cors_allowed_origins validated in IsValidConfig; client GC routes keep GET with the check applied, refuse other methods; alloc restart PUT/POST only; /v1/var/ preflight grants writes to listed origins only; api GC calls use PUT and no longer decode an empty body. Review MINOR, one fix round. |
| 24.6 | Optional Host header allowlist for the agent HTTP listener |  | DONE (2026-12-23) | PR #354 merged b121aea6c0: opt-in http_allowed_hosts, 421 for unknown Host |
| 24.7 | List filters evaluate against redacted objects: nodes, allocations, jobs, CSI volumes |  | DONE (2026-12-23) | PR #340 merged 710e45f840: named sensitive fields hidden from list-only filter tokens, 400 naming the field |
| 24.8 | Wildcard namespace authorisation in the event stream and search |  | DONE (2026-12-25) | PR #366 merged e8d8babd73. Wildcard-namespace event stream, prefix search and variable search now filter per object namespace; no new refusals. |
| 24.9 | Namespace checks in CSI register and create, scaling policy read, service registration read |  | DONE (2026-12-25) | PR #367 merged 7e82300d62. CSI register/create check each volume's namespace; scaling policy read checks the holding job's namespace; workload identities read services in their own namespace only (owner decision, breaking-change note). |
| 24.10 | /v1/jobs/parse bounds nesting depth and input size |  | TODO | S F4 |
| 24.11 | Node.UpdateStatus checks the node secret; no node connection without a session; recover on the streaming RPC path; three handlers return after failed authentication |  | TODO | A F201/F203/F205. Confirm first that Nomad 1.6.5 clients and every Wander release send the secret, otherwise warn only |

## Phase 25: Security fixes: MEDIUM and LOW findings (0.3.0)

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| 25.1 | Escape IDs in htmx URLs, response headers and the exec WebSocket URL |  | TODO | S F21/F27/F30/F39/F46/F49/F51/F54/F83 |
| 25.2 | UI validates and escapes IDs before building internal API URLs |  | TODO | S F32/F61/F64/F68/F70/F81 |
| 25.3 | Task-written files and API errors are served with safe content types |  | TODO | S F22/F23/F44/F84/F85 |
| 25.4 | UI stream and exec WebSocket: goroutine and connection leaks, write lock, frame limits |  | TODO | S F19/F28/F29/F34/F41/F63/F66/F79 |
| 25.5 | Size and resource limits: request bodies, pre-auth exec handshake, group count, file preview, task API server, trace profile, UI token cache, UI connection quota |  | TODO | S F10/F11/F36/F37/F38/F62/F65/F72/F77, A F105. Limits must sit above every legitimate use |
| 25.6 | Secrets and internals in agent responses and logs |  | TODO | S F12/F14/F31/F57/F71/F78/F82/F86/F87 |
| 25.7 | Allocation directory: symlink races and case folding |  | TODO | S F35/F45/F53/F58 |
| 25.8 | Consul service client: one bad ID no longer stops sync, path escaping, sidecar-suffix deregistration |  | TODO | S F40/F52/F74 |
| 25.9 | ACL state: workload-identity policy match, auth-method updates, event subscriptions on role or token change, ACL check before admission validators |  | TODO | S F13/F33/F55/F59/F80 |
| 25.10 | Smaller items: host volume register path, nil gateway bind address, -dev-connect bind, token cookie scope, policy edit with empty rules, preview highlighter, htmx history cache |  | TODO | S F24/F26/F42/F43/F60/F69/F75 |
| 25.11 | Opt-in cross-origin allowlist http_api_cors_allowed_origins; today's grant stays the default |  | TODO | S F25, A F102. Owner decision: something needs cross-origin access |
| 25.12 | Legacy RPC connection modes off by default behind limits.rpc_legacy_modes, after the regression suite runs with and without the patch on a local dev agent |  | TODO | A F101. Last task of the phase |
| 25.13 | Docs only: bind-address help text and comment, join without a token, boolean merge across configuration sources, packaged default as a documented risk |  | TODO | S F8/F17, A F106/F204/F308. All intended behaviour by owner decision |

## Phase 26: Security fixes found during phase 24 (0.3.0) — 2 tasks completed 2026-12-24 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 27: Security fixes found during phase 26 (0.3.0)

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| 27.1 | Server: a write to the Raft log carries no caller credential |  | DONE (2026-12-24) | PR #364 merged 9699d9b5a7: raftApplyFuture encodes a copy of the request with AuthToken blank; cancelCancelableEvals drops LeaderACL. Drain updates keep their token (the FSM resolves it) and move to their own task. Left for later: Alloc.UpdateDesiredTransition writes caller-supplied evals unfiltered; operator raft logs prints whole entries; no guard for request types that nest requests in a slice |
| 27.2 | Core scheduler: the variable re-encryption follow-up evaluation is accepted and run |  | TODO | Found in the 26.1 review. Enqueue on the leader's broker directly, not through Eval.Create. needs: 27.1 |
| 27.3 | Server RPC: a core evaluation is accepted only from the leader itself |  | TODO | Found in the 26.1 review. Mixed versions must keep garbage collection working |

## Phase 28: Security fixes found during phase 27 (0.3.0)

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| 28.1 | Server: a node drain update is recorded in the Raft log without the caller's credential, and still records who started the drain |  | DONE (2026-12-25) | PR #365 merged 54b6346d8c: NodeUpdateDrainRequest.AccessorID set by the leader, caller value discarded, token stripped when the accessor is set; FSM reads the token if present, else the accessor. Writing gated on Wander 0.3.1 (owner decision 2026-12-25) because the gate ignores -dev suffixes; 0.3.0 ships the reader only. Must stay merged before version.go moves to 0.3.1-dev |
| 28.2 | Server: evaluations supplied to Alloc.UpdateDesiredTransition are stored without a caller-supplied leader token; operator raft logs redacts credentials |  | TODO | From the 27.1 review |
