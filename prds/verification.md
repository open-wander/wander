# Verification: dynamic host volumes

PRD: [prd-dynamic-host-volumes.md](active/prd-dynamic-host-volumes.md)
Date: 2026-12-03, main at 455eab0d75 (after the 0.1.4 release).
Rigor: adversarial. Three verifiers per user story (implementation exists, tests exercise it, edge cases), majority vote, then one completeness critic over all verdicts. 55 agents, read-only, narrow test runs on macOS. Linux-only and integration tests were read, not run. Critic downgrades were applied; nothing was upgraded.

## Result

| Verdict | Count | Stories |
|---|---|---|
| PASS | 9 | US-002, US-003, US-005, US-006, US-008, US-011, US-012, US-016, US-018 |
| PARTIAL | 9 | US-001, US-004, US-007, US-009, US-010, US-013, US-014, US-015, US-017 |
| FAIL | 0 | |

No requirement is unimplemented. The PARTIAL verdicts come from the defects and test gaps below.

| Story | Verdict | Lenses (exists / tested / edge cases) | Reason |
|---|---|---|---|
| US-001 | PARTIAL | PARTIAL / PASS / PARTIAL | Unsupported mode error does not name the value (G10) |
| US-002 | PASS | PASS / PARTIAL / PASS | No test re-reads a record after leader change or restart (T3) |
| US-003 | PASS | PASS / PARTIAL / PASS | No test for the same name on a second node (T1) |
| US-004 | PARTIAL | PARTIAL / PARTIAL / PARTIAL | Reload does not rescan plugins (D8) |
| US-005 | PASS | PASS / PASS / PASS | |
| US-006 | PASS | PASS / PASS / PARTIAL | Unavailable reply stored as ready (D6); escaped values not redacted (D7) |
| US-007 | PARTIAL | PASS / PASS / PARTIAL, critic | Registered path inside a managed volume directory is deleted with it (D1) |
| US-008 | PASS | PASS / PASS / PASS | |
| US-009 | PARTIAL | PASS / PASS / PARTIAL, critic | Applier misses a stopped writer still running on its client (D2) |
| US-010 | PARTIAL | PASS / PARTIAL / PARTIAL | Sticky scaling on a single-writer volume untested (T2); canary can take a second claim (known gap) |
| US-011 | PASS | PASS / PASS / PASS | |
| US-012 | PASS | PASS / PASS / PASS | |
| US-013 | PARTIAL | PARTIAL / PASS / PARTIAL | No node or plugin filter in `volume status` (G11) |
| US-014 | PARTIAL | PASS / PASS / PARTIAL, critic | CLI delete and deregister need read as well as delete (D3) |
| US-015 | PARTIAL | PASS / PARTIAL / PARTIAL | Stale browser test (D4); UI shows actions a deny rule refuses (D9) |
| US-016 | PASS | PASS / PASS / PASS | |
| US-017 | PARTIAL | PASS / PARTIAL / PARTIAL, critic | `Sticky` not version-gated (D5); integration gaps (T4); no recorded mutation run for gate tests (T5) |
| US-018 | PASS | PASS / PASS / PARTIAL | Private-name scan selected files by path words (T6) |

## Defects

- **D1 (data loss).** `Manager.AddRegistered` (`client/hostvolume/manager.go:1168-1230`) does not refuse a path at or under another built-in volume's directory (`host_volumes_dir/<id>`). Registering vol-a at `<root>/vol-b` and then deleting built-in vol-b removes vol-a's data through `root.RemoveAll`. DHV-B-110 promises a registered path is never removed; it is tested only for the registered volume's own ID. Confirmed with an overlay probe.
- **D2 (two writers).** The plan applier counts only non-terminal allocations (`nomad/plan_apply.go:759`). A writer placed and stopped by the server after the scheduler's snapshot, but still running on its client, is seen by neither the scheduler nor the applier, so a second single-node-writer can commit. `plan_apply_test.go:1636-1650` pins this as allowed, on the assumption that the scheduler catches it.
- **D3 (ACL, CLI).** `wander volume delete` and `volume deregister` for host volumes call List (`command/volume_host_common.go:115`) and Info (`command/volume_delete_host.go:36`) first, which need `host-volume-read`. A token with only `host-volume-delete` gets 403, although the API accepts it and the help text (`command/volume_delete.go:45`) says delete is enough. No CLI test uses a delete-only token.
- **D4 (stale test).** `ui/tests/e2e/specs/host-volumes.spec.ts:236` expects "Minimum capacity must not exceed the maximum" for a minimum without a maximum, which #130 made valid. It fails locally. `TestHostVolumeBrowserStates` is not in the CI browser job (`test-core.yaml:136`), so CI did not notice.
- **D5 (mixed versions).** `Job.Register` is not version-gated, so an older follower's FSM drops the new `Sticky` field (`nomad/structs/volumes.go:121`) and its job state diverges from the leader's. Provenance line 692 records a related known gap as stale.
- **D6.** A client "unavailable" reply to a create is stored as `ready` in Raft (`nomad/host_volume_create.go:562-566`) without a fresh plugin result. Placement is safe, because the node must advertise the volume (`scheduler/feasible.go:348`), but the API shows `ready` until the next node update.
- **D7.** Plugin output redaction (`client/hostvolume/operation.go:451`) matches literal parameter values only. A value with a quote or control character, echoed in its JSON-escaped form, is not redacted. Confirmed in a scratch test.
- **D8.** `Client.Reload` runs only reloadable fingerprinters (`client/fingerprint_manager.go:115-123`). The host volume plugin fingerprinter has no `Reload`, so a SIGHUP does not rescan plugins; the 60 s periodic pass does. Records and allocations do survive a reload.
- **D9 (UI only).** `HasCapability` (`ui/handlers/permissions.go:189-212`) lets a glob rule grant over an exact or deny rule. With `prod` denied and `*` holding `host-volume-write`, the UI shows Delete for `prod` and the server refuses it. Server enforcement is correct.

## Policy differences without a recorded owner decision

- **G10.** The API error for an unsupported mode reads `RequestedCapabilities: unsupported` and does not name the value or the field, because `hostVolumeValidationError` (`nomad/host_volume_create.go:255-285`) strips values from client-visible errors. The PRD asks for the value. Provenance records the stripping as policy; no owner decision replaces the criterion.
- **G11.** `wander volume status -type host` has no node or plugin filter, although the API supports `node_id` and `node_pool` (`api/host_volumes.go:229`). DHV-B-061 drops them as policy; no owner decision covers it.

## Test gaps

- **T1.** No test registers the same name on a second node; removing the node check at `nomad/host_volume_create.go:510` goes unnoticed.
- **T2.** No test scales a sticky group on a single-writer volume.
- **T3.** No test re-reads a volume record by ID after a leader change or server restart; the integration failover test checks the delete outcome only.
- **T4.** Integration covers amd64, arm64, client restart, leader failover and ACL namespaces. It mounts dynamic volumes with `exec` only, never Docker, and never restores a server snapshot. Section 7 asks for both.
- **T5.** No recorded mutation run for the Raft version gate and readiness negative tests (FR-35). The progress log also records three breaks of test-first work (`progress.md:1393, 1475, 1747`), each followed by a mutation run.
- **T6.** The private-name scan in the provenance review (`docs/compatibility/dynamic-host-volumes-provenance.md:2116-2133`) chose files by path words and skipped fixtures in `command/volume_host*_test.go`, `client/allocrunner/taskrunner/volume_hook*_test.go` and `command/agent/testdata/basic.hcl`. Sampled values are synthetic.

## Invariant sweep

57 invariants from four areas (client volume manager and built-in plugin, server state and Raft gate, scheduling and claims, access control) were broken one at a time with `go test -overlay`, without touching the working tree. A deliberate break of the capacity check was confirmed to fail `TestDynamicHostVolumeCapacityValidation` before the sweep started.

swept 57: 55 guarded, 1 confirmed unguarded, 1 refuted, 0 could-not-break or stale

- **Confirmed, low.** Disabling the `os.SameFile` comparison in `CreateBuiltin` (`client/hostvolume/builtin.go:264`) leaves every test green. The symlink and FIFO swap tests are refused earlier by `O_NOFOLLOW|O_DIRECTORY`, so only a swap of one real directory for another reaches the check, and no test does that. Reaching it needs write access to the root-owned managed directory. Task V.20.
- **Refuted.** A plan writing a sticky claim for a job that no longer exists is guarded by `TestStateStore_UpsertPlanResults_ClaimOfDeletedJobSkipped`.

## Follow-up: test gaps closed

Recorded 2026-12-03 on branch `test/dhv-coverage-gaps`.

- **T1 (V.12).** `TestHostVolumeCreate_NameConflict/the_same_name_on_another_node_is_free` creates and registers names that a record on another node holds. Removing the node comparison at `nomad/host_volume_create.go:510` now fails it.
- **T2 (V.13).** `TestServiceSched_DynamicHostVolume_StickyScaleSingleWriter` scales a sticky group on `single-node-single-writer` volumes: the new allocation takes the other node's volume, and one with no free volume is reported. Disabling the scheduler's writer check fails it; the existing scale test, on `single-node-writer`, did not.
- **T3 (V.14).** `TestHostVolume_ReadAfterLeaderChange` and `TestHostVolume_ReadAfterRestart` read a ready record by ID, unchanged, from the remaining servers after the leader leaves and after a restart from the data directory.
- **T5 (V.16).** Mutation run over the Raft version gate and node readiness refusals, each break applied with `go test -overlay` and run against `go test ./nomad/ -run 'HostVolume|DynamicHostVolume|ServersMeetMinimumWanderVersion|VersionGate'`. 13 of 13 caught:

| Mutant | Caught by |
|---|---|
| Untagged or older server passes the gate | `TestHostVolume_VersionGate`, `TestHostVolumeRemove_VersionGate` and 7 more |
| A failed server is ignored | `TestServersMeetMinimumWanderVersion` |
| No server at all passes | `TestServersMeetMinimumWanderVersion` |
| Gate removed at Raft submission | `TestServer_DynamicHostVolumeRaftApplyGate` and 8 more |
| Other message types pass the gate | `TestHostVolumeRemoveOrphan_Refusals` |
| Register: node not ready, draining, ineligible, pool mismatch accepted (4) | `TestHostVolumeRegister_NodeChecks`, `TestRegisterHostVolumeNode_Draining` |
| Create: node not ready, ineligible, draining, unhealthy plugin selected (4) | `TestSelectDynamicHostVolumeNode`, `TestHostVolumeCreate_NoEligibleNode` |

- **T6 (V.17).** Scans rerun. Private names, e-mail addresses and the author names of `git log wander-v0.1.1..HEAD` over the whole tracked tree; versions, URLs and addresses over the host volume file set, now including `command/volume_host*_test.go`, `client/allocrunner/taskrunner/volume_hook*_test.go` and `command/agent/testdata/basic.hcl`. No hit in any host volume file. The three files the first scan skipped hold only inherited synthetic addresses and synthetic paths. The private-name list used was assembled for this run, because the list of the first scan is not available; it is kept outside the repository. Hits outside the host volume work were reported to the owner.
- **Sweep gap (V.20).** `TestBuiltin_DirectorySwappedInAfterInspection` swaps a real directory in after inspection; only the identity comparison refuses it. Disabling `os.SameFile` at `client/hostvolume/builtin.go:264` now fails it.

T4 (V.15, integration scenarios) is not covered here.

## Raw results

The per-lens verdicts and evidence for every criterion are in the workflow journals of runs `wf_0fc78dc4-5c9` (verify) and `wf_a1906f62-236` (sweep); this file keeps the reconciled outcome.
