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

## Phase 24: Security fixes: HIGH findings and ready patches (0.3.0) — 11 tasks completed 2026-12-26 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 25: Security fixes: MEDIUM and LOW findings (0.3.0) — 13 tasks completed 2026-12-26 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 26: Security fixes found during phase 24 (0.3.0) — 2 tasks completed 2026-12-24 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 27: Security fixes found during phase 26 (0.3.0) — 3 tasks completed 2026-12-26 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 28: Security fixes found during phase 27 (0.3.0) — 2 tasks completed 2026-12-26 (see [TASKS-archive.md](TASKS-archive.md))

## Phase 29: External admission controllers (phase 1)

[prd-admission-controllers.md](backlog/prd-admission-controllers.md), issue #192,
PRD merged in #223. Owner decisions 2026-12-28: implement the PRD's phase 1 in
full (US-001 to US-011 and US-014) as stacked pull requests, one per task;
phase 2 (remote controllers over mutual TLS, US-012 and US-013) ships in a later
release; the audit record version gate names 0.4.0, because a 0.3.0 gate would
also be met by in-flight 0.3.0-dev servers that drop the field, as recorded on
`minWanderVersionDrainAccessor`.

Clean-room evidence for every task: current Wander source, the proposal and
comments in issue #192, NACP's own design and public documentation, and the
public prior art listed in section 3 of the PRD. No Nomad source, tests,
patches, changelogs or documentation after 1.6.5, and nothing from Nomad
Enterprise.

Pull requests, stacked in this order from the fork and all targeting `main`
because a cross-fork pull request cannot target a branch of the base repository:
A.1 #391, A.2 #392, A.3 #393, A.4 #394, A.5 #395, A.6 #396, A.7 #397, A.8 #398,
A.9 #399, A.10 #400, A.11 #401, A.12 #402. Each diff stays cumulative until the
ones below it have merged. Release notes live in `.changelog/395.txt` to
`.changelog/401.txt`; A.1 to A.4 are not user-visible on their own and A.12 is
documentation.

Implementation notes: `go-plugin` is upgraded from v1.4.10 to v1.5.2 in A.4 for
`ClientConfig.SkipHostEnv`, which is what keeps the server's own environment —
`VAULT_TOKEN` included — out of a controller process. Until A.6, a temporary
guard in `convertServerConfig` refused to start a server that had controllers
configured, so no commit on `main` could accept an admission block and then
enforce nothing; A.6 removed it. `github.com/evanphx/json-patch/v5`
(BSD-3-Clause) is added in A.6 for RFC 6902 patches; its licence record is part
of A.12.

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| A.1 | Protocol module `wander.admission.v1` | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-28) | US-003. Separate Go module `admission/` so a controller imports the protocol without the server module: `.proto` and generated Go, the Wander-owned plugin handshake, a `Serve` helper, and the conformance test kit |
| A.2 | Job conversion package | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-28) | Section 7. Move `ApiJobToStructJob` out of `command/agent` into `jobconv/`, which `nomad/` can import, with no behaviour change, and add a strict variant that errors instead of dropping or panicking |
| A.3 | Controller configuration and path checks | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-28) | US-001, FR-4. The server `admission` block, validation, merge order across `-config` files, the configuration fingerprint, and the `StrictModes`-style walk over `plugin_dir` and its parents |
| A.4 | Plugin binary runtime | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-28) | US-002, FR-3. Copy the opened binary, hash the copy, execute the copy; empty environment; never root; supervision with backoff; `Describe` and protocol negotiation; selective restart on reload |
| A.5 | Pipeline order, built-in hooks only | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-004. Request context on the hook interfaces, request checks ahead of admission, `PreserveCounts` before the mutators with a retryable conflict, `Job.Plan` namespace check and `validateJobUpdate`, `revert` set server-side |
| A.6 | External stage and mutation guards | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-004 steps 4 and 8, US-006, US-007, US-009. Adapters, the request a controller receives, the guarded field list with a round-trip copy-back test, failure policy and HTTP status codes |
| A.7 | Scale and Dispatch | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-005. External validators only, dedicated scale and dispatch request fields, `Warnings` on the dispatch response, no controllers for periodic launches or deployment auto-revert |
| A.8 | Admission audit record | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-008, FR-11. Record without values, its own state table, snapshot type and `JobAdmission` event topic, eviction and purge, the 0.4.0 version gate, and the `wander.admission` metrics |
| A.9 | Configuration consistency across servers | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-010, FR-12. The `wander_admission` gossip tag, `SetTags` on reload, and a warning for a same-region peer whose fingerprint differs |
| A.10 | Admission summary: API and CLI | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-014. `GET /v1/job/:job_id/admission`, `api.Jobs().Admission`, the `job inspect` stderr note and `-admission`, and the plan response summary |
| A.11 | Admission summary: UI | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-014. The Definition tab notice and switch to the stored job with markers, removals listed separately, and controller markers in the plan diff |
| A.12 | Documentation, threat model and release notes | [prd-admission-controllers.md](backlog/prd-admission-controllers.md) | DONE (2026-12-29) | US-011. Operations guide with the recovery runbook and the security model, protocol guide for controller authors, the NACP plugin example, provenance and licence records, and `norman secure` |
