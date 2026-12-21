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

## Phase 23: UI fixes from the live cluster check (0.3.0)

| # | Task | PRD | Status | Notes |
|---|------|-----|--------|-------|
| 23.1 | Global search: link allocation results by allocation ID (the fuzzy match ID is the allocation name; the ID is in Scope[1]) and link task results to the task page, not the task group page |  | DONE (2026-12-21) | PR #316. Alloc results link by Scope[1]; tasks keep group link (no alloc in scope; 1.6.5 shows no task results). Review MINOR. |
| 23.2 | Missing resources render the styled not-found page: unknown /ui/ paths, server detail, variable detail, an allocation with a short or invalid ID, and an unknown task group; convert the remaining plain http.NotFound navigation sites |  | DONE (2026-12-21) | PR #320. Styled 404 for unknown paths, servers, variables, allocations (non-UUID IDs), task groups; real upstream failures render cluster-unavailable. 46 subtests fail on main. Review MINOR: malformed alloc ID detected by matching the server's error text. |
| 23.3 | Show allocation and task times in one time zone: the task card shows UTC while Recent Events and the events list show local time, so events look out of order |  | DONE (2026-12-21) | PR #318. Task StartedAt/FinishedAt and file ModTime converted to local like all other server-formatted times. Follow-ups: host volume detail (UTC with MST suffix) and deployments.go JSON timestamp. |
| 23.4 | Back after reloading the standalone not-found page must restore the previous page instead of leaving the 404 on screen |  | DONE (2026-12-21) | PR #321. Standalone error pages have no htmx; popstate reload script. Reproduced in a browser on main and fixed on the branch; release smoke test added. Review MINOR. |
| 23.5 | Show service health-check status on the services list, service detail and the job Services tab (allocation page already has it) |  | DONE (2026-12-21) | PR #319. Health roll-up on service detail and job Services tab; per-row htmx fragment on list; shared fetchAllocationChecks and badge; fragment answers 200 on errors. Registration table alloc/job/client links still unscoped (pre-existing). |
| 23.6 | Redirect /ui/optimize to /ui/jobs as Nomad 1.6.5 OSS does, and make the access-control pages say ACLs are disabled instead of asking for a management token when ACLs are off |  | DONE (2026-12-21) | PR #317. /ui/optimize 302 to /ui/jobs with ns/region; access control shows ACL-disabled notice (200, writes 409). |
| 23.7 | Cosmetic: service tags overflow on services pages and job Services tab, deployment Progress column clipped, allocation live services address clipped, long file names in the files tree indistinguishable, log footer line count wrong, two clear icons in the search box, no padding on the in-shell error panel |  | DONE (2026-12-21) | PR #322. Items a-g; log line count test fails on main (3). Tags use wrap-anywhere after review. (b),(c) visual only. Review MINOR. |
| 23.8 | Update docs/plans/ui-route-parity-matrix.md and docs/plans/ui-feature-status.md for the phase 15 to 23 work |  | TODO | needs: all other tasks in this phase. Orchestrator task. |
