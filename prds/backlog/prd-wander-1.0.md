# PRD: Wander 1.0

Status: research draft, 2026-11-29. Not imported into TASKS.md.

## 1. Introduction

Wander is an MPL-2.0 workload orchestrator that continues HashiCorp Nomad
1.6.5. Releases 0.1.0 and 0.1.1 are drop-in replacements for Nomad 1.6.5 with a
new HTMX web UI. Release 0.1.2 adds dynamic host volumes, built clean-room.

Wander 1.0 is the release at which an outside team can adopt Wander without
talking to the maintainers first. That means:

- a written compatibility promise for every 1.x release;
- the features that operators moving from later Nomad releases need;
- release-gated builds on every platform Wander ships today;
- install packages, a published documentation site and a support and security
  policy;
- a clear project governance model.

This PRD defines the criteria for 1.0 and orders the remaining work into
releases. Each release below becomes its own PRD or norman phase when it starts.

## 2. Goals

- G-1: A written 1.x compatibility promise covers the HTTP API, the job
  specification, the CLI, agent configuration, the Go `api` package and the
  on-disk and Raft formats.
- G-2: An operator can move a cluster from Nomad 1.6.5, or from a later Nomad
  release that uses only the features listed in US-005 to US-008 and the job
  `secret` block, to Wander without changing job files.
- G-3: Every platform built today passes a release gate: Linux amd64 and
  arm64, Darwin amd64 and arm64, and Windows amd64. Linux arm (32-bit) is built
  and must start under emulation, but is not tested on that platform (owner
  decision 2026-12-16).
- G-4: Security fixes are provided for the latest two 1.x minor releases.
- G-5: Upgrade from Nomad 1.6.5 and from every Wander 0.1.x and 0.x release is
  supported in place, with a documented rollback.
- G-6: gosec runs on the whole repository in CI with no unresolved HIGH or
  MEDIUM findings, and every UI write route is protected against cross-site
  requests.
- G-7: The documentation site, install packages, update check and
  Terraform/OpenTofu provider are published.

## 3. Release plan

| Release | Content | User stories |
| --- | --- | --- |
| 0.1.2 | Dynamic host volumes; the pending security advisory. Released. | (done in the dynamic host volume PRD) |
| 0.2.0 | Security cleanup: gosec G.1 and G.2, a whole-repository gosec gate, UI write protection (U.1), the known flaky tests and races, and the dynamic host volume release-gate follow-ups (R.1 to R.3 in `prds/TASKS.md`). Vault and OpenBao integration through workload identity (owner decision 2026-12-01, `prds/done/prd-workload-identity-vault.md`, issue #126), planned for 0.3.0, shipped here. Released 2026-12-13; 0.2.1 (2026-12-14) publishes the Docker image for linux/arm64 as well as linux/amd64. | US-001 to US-004 |
| 0.2.2 | Job `ui` block (issue #241; owner decision 2026-12-15, moved from 0.3.0 because job files with the block fail to parse today). Made on main and backported to release/0.2.x. | US-005 |
| 0.3.0 | Migration features: unknown-field warnings, export of a cluster to an encrypted file and push into Wander. The `policy-override` ACL capability name (#235) is accepted once every server runs 0.3.0. The job `secret` block (issue #264, `prds/backlog/prd-secret-block.md`; owner decision 2026-12-18), because migrated jobs that use it fail to parse today. | US-006 to US-008 |
| 0.4.0 | Update check v1 in the agent, merged; the update service runs from `open-wander/updates`. Small job, CLI, client and ACL features from #263 (#289, #294, #297, #389), merged. Deployments for system jobs (#293): the scheduler change they need is merged (#406), the feature is still to come. | US-009, US-010 |
| 0.5.0 | Terraform/OpenTofu provider for Wander, first release (separate repository, not yet created). External admission controllers (issue #192, `prds/backlog/prd-admission-controllers.md`, pull requests #391 to #402; moved from 0.4.0 on 2026-12-31). | US-011 |
| 0.9.0 | Release candidate: compatibility promise, deprecation policy, platform gates, packages, documentation site, governance, support policy. Inherited version checks read the Wander release instead of the frozen Nomad compatibility version (owner decision 2026-12-31, moved from 0.4.0). | US-012 to US-019 |
| 1.0.0 | 0.9.x with no open release-blocking issue for 30 days | US-020 |

The order puts security first because a community release cannot ship
known HIGH findings, and puts the compatibility promise last because the
migration features change the surface it freezes.

Not yet placed in a release: Consul login through workload identity (issue
#204, PRD in pull request #208). It gets a release when its PRD is accepted.

## 4. User stories

### US-001: Resolve gosec findings on Wander-written code

**Description:** As a maintainer, I want every gosec finding on Wander-written
lines resolved so that the code Wander adds meets its own security bar.

**Acceptance Criteria:**

- [ ] `gosec ./...` on main reports zero HIGH and zero MEDIUM findings on lines
  whose `git blame` commit is not in the history of tag `v1.6.5`.
- [ ] Each remaining LOW finding on such lines has an inline
  `#nosec <rule> -- <reason>` comment with a reason of at least five words.
- [ ] The 42 findings counted on 2026-11-28 (TASKS G.1) are each listed in the
  PR as fixed or suppressed, with the file and line.

### US-002: Triage gosec findings in inherited code and gate the repository

**Description:** As a maintainer, I want the inherited findings triaged and the
whole repository gated so that new findings anywhere fail CI.

**Acceptance Criteria:**

- [ ] Every HIGH and MEDIUM finding in inherited code is fixed or carries a
  `#nosec` comment with a reason; the count of unresolved HIGH and MEDIUM
  findings reported by `gosec ./...` is 0.
- [ ] The CI security job runs gosec on the whole repository and fails when any
  unsuppressed HIGH or MEDIUM finding exists, not only on changed lines.
- [ ] A test PR that adds `exec.Command(userInput)` without a suppression fails
  the security job.

### US-003: Protect every UI write route against cross-site requests

**Description:** As an operator who runs Wander with ACLs disabled, I want the
UI to refuse cross-site writes so that a page on another site cannot change my
cluster through my browser.

**Acceptance Criteria:**

- [ ] Every UI route that accepts POST, PUT, PATCH or DELETE refuses a request
  with `Sec-Fetch-Site: cross-site` with status 403 and makes no API call.
- [ ] Every such route accepts an htmx request, a request with
  `Sec-Fetch-Site: same-origin`, or one whose `Origin` host equals the request
  host, and refuses a request with none of these with 403.
- [ ] A router-level test enumerates the registered write routes and fails if a
  route is added without the protection.

### US-004: Remove known flaky tests and data races

**Description:** As a contributor, I want a stable test suite so that a red CI
run means a real defect.

**Acceptance Criteria:**

- [ ] `TestHostVolumeRemoveOrphan_Audit` and `TestHostVolumeRemoveOrphan_Refusals`
  pass 20 of 20 runs with `go test ./nomad/ -run 'TestHostVolumeRemove' -race`
  and `CI` unset.
- [ ] `TestCoreScheduler_JobGC_StoppedRemovesDynamicHostVolumeClaims` and
  `TestHostVolumeReconcile_Leadership` report no data race in 20 runs with
  `-race`.
- [ ] CI runs the `nomad`, `client` and `scheduler` test groups with `-race`
  at least once per day on main.

### US-005: Accept the job `ui` block

**Description:** As an operator moving from a later Nomad release, I want job
files with a `ui` block to register so that I do not have to edit them.

**Acceptance Criteria:**

- [ ] A job file with a `ui` block containing a description and links
  registers, and `GET /v1/job/:id` returns the block with the same values.
- [ ] The JSON form uses the keys `Ui`, `Description`, `Links`, `Label` and
  `Url`.
- [ ] The Wander UI job page renders the description as GitHub Flavored
  Markdown through a sanitiser: raw HTML is dropped and only `http`, `https`
  and `mailto` links survive. Link text and URLs are escaped. (Owner decision
  2026-12-15.)
- [ ] A link without a label or URL, or with a URL whose scheme is not `http` or
  `https`, is refused on register with a 400 that names the field.
- [ ] Register refuses, with a 400 that names the field, a description over
  64 KiB, more than 20 links, a label over 256 bytes or a URL over 2048 bytes.
  (Owner decision 2026-12-15: generous caps; the public documentation states
  no limits.)
- [ ] Registering a job with a `ui` block is refused with 503 while any server
  runs a version older than 0.2.2.
- [ ] The field names come from public documentation only, recorded in a
  provenance file as interface evidence.

### US-006: Warn about unknown job fields on register

**Description:** As an operator, I want a warning when a job file uses a field
Wander does not know so that a feature that is silently ignored does not
surprise me in production.

**Acceptance Criteria:**

- [ ] The CLI job file parser accepts an unknown block or attribute and passes
  it to the server instead of failing with "Unsupported block type", so a job
  file from a later Nomad release reaches the register checks below.
- [ ] Registering a job with an unknown top-level or block field succeeds and
  the response `Warnings` lists each unknown field by its path, for example
  `group "web" -> task "app": unknown field "foo"`.
- [ ] `wander job run` and `wander job plan` print the warnings to stderr and
  exit 0.
- [ ] A job with no unknown fields returns no warnings.
- [ ] An agent option turns the warnings into errors: with it set, the same job
  is refused with 400 listing the same paths.

### US-007: Export a cluster to an encrypted file

**Description:** As an operator moving from a cluster that cannot be upgraded in
place, I want to save its configuration and jobs in one encrypted file so that
I can set up the Wander cluster from it when the new cluster is ready.

**Acceptance Criteria:**

- [ ] `wander operator migrate export -source-address <url> -out <file>` reads
  namespaces, node pools, ACL policies and roles, variables, host volume
  registrations and jobs from the source through its public HTTP API, and
  writes them to one file. It makes no change to the source.
- [ ] Each job is saved with the job file it was submitted with, where the
  source kept one, and otherwise as the JSON job the API returns.
- [ ] **Decision (owner, 2026-12-14):** ACL tokens are never migrated, because
  carrying secret IDs to another cluster would weaken trust in both. The export
  lists each token's name, type, policies, roles, whether it is global and its
  expiry, so the operator knows which tokens to create on Wander. It does not
  contain accessor IDs or secret IDs.
- [ ] **Decision (owner, 2026-12-14):** the whole file is encrypted with age
  (`filippo.io/age`). By default the operator enters a passphrase. With
  `-recipient <public key>` the file is encrypted to a key pair instead, and
  `wander operator migrate keygen` creates the key pair. A file is never
  written unencrypted, also not as a temporary file.
- [ ] The file starts with a manifest: the source address and version, the
  export time, and a count of each object type. The manifest is inside the
  encryption.
- [ ] An object the export cannot read, for example a namespace the token has no
  access to, is listed with the reason and does not stop the export.
- [ ] Variable values and the passphrase are never printed, also not in errors
  or with `-dry-run`.

### US-008: Push an export to a Wander cluster

**Description:** As an operator, I want to load an export into a configured
Wander cluster, and then move jobs across one at a time or all together, so
that no workload runs on both clusters before I choose to switch it.

**Acceptance Criteria:**

- [ ] `wander operator migrate push <file>` asks for the passphrase, or takes
  `-identity <private key file>`, and refuses a file that fails to decrypt or
  has been changed, before it creates anything.
- [ ] It creates namespaces and node pools, then ACL policies and roles, then
  variables, then host volume registrations, in that order.
- [ ] **Decision (owner, 2026-12-14):** jobs are deployed only when asked:
  `-job <name>` for one job, `-jobs all` for every job. Without either, no job
  is registered. The tool never stops a job on the source; the operator stops
  it there when they switch it.
- [ ] `-dry-run` lists every object it would create and every object it cannot
  create, with the reason, and creates nothing.
- [ ] Running it again creates nothing that exists and reports each object as
  already present.
- [ ] It ends with the list of ACL tokens to create, from the export: name,
  type, policies, roles, global and expiry. It creates no tokens.
- [ ] Clusters on Nomad 1.6.5 do not need export and push: the operations guide
  sends them to the in-place upgrade.

### US-009: Check for updates from each agent

**Description:** As an operator, I want each agent to tell me when a newer or
security release exists so that I learn about fixes without watching the
repository. Detailed design: `prds/research/prd-update-check-v1.md`.

**Acceptance Criteria:**

- [ ] The acceptance criteria of `prd-update-check-v1.md` are met.
- [ ] With `disable_update_check = true` or `WANDER_DISABLE_UPDATE_CHECK=1`, an
  agent makes no request to `updates.openwander.org`, shown by a test with a
  recording HTTP server.

### US-010: Run the update service

**Description:** As a maintainer, I want the update service running so that
agents have something to ask.

**Acceptance Criteria:**

- [ ] `POST https://updates.openwander.org/v1/check` answers the v1 request
  format with the latest release, its notes URL and the security advisories
  with their affected and fixed versions, from the `wander` product file.
- [ ] `GET https://updates.openwander.org/v1/<product>/latest.json` serves the
  static product file for each Open Wander product, counting nothing. Ramble
  uses it for its CLI and server (owner decision 2026-12-04).
- [ ] The service, the product file generator and a shared Go client package
  live in the public repository `open-wander/updates`, with their own tests
  and deployment notes. The generator builds each product file from that
  product's published GitHub releases and security advisories.
- [ ] The service stores only the fields listed in `prd-update-check-v1.md`.

### US-011: Publish a Terraform/OpenTofu provider

**Description:** As an operator who manages infrastructure as code, I want a
provider so that I can manage Wander objects with Terraform or OpenTofu.

**Acceptance Criteria:**

- [ ] A provider in its own repository manages jobs, namespaces, node pools,
  ACL policies, roles and tokens, variables and dynamic host volumes.
- [ ] Its acceptance tests run against a real Wander agent in CI, with both
  Terraform and OpenTofu.
- [ ] It is published to the OpenTofu registry and the Terraform registry.
- [ ] It is built clean-room: no source from the HashiCorp Nomad provider
  releases is used (decision recorded in its own PRD).

### US-012: Publish the 1.x compatibility promise

**Description:** As an adopter, I want to know what will not break during 1.x
so that I can plan upgrades.

**Acceptance Criteria:**

- [ ] `docs/compatibility/1.x-promise.md` lists the covered surfaces: HTTP API
  paths and fields, job specification, CLI commands and flags, agent
  configuration, the Go `api` package, Raft and snapshot formats, client state
  format.
- [ ] For each surface it states what may change in a minor release (additions
  only) and what needs a major release (removal, rename, changed meaning).
- [ ] A CI job compares the HTTP API, CLI flags and job specification fields of
  a PR against the last 1.x release and fails on a removal or rename. The
  check runs on a synthetic PR that removes one CLI flag and fails.

### US-013: Publish a deprecation policy

**Description:** As an adopter, I want warning before a feature is removed.

**Acceptance Criteria:**

- [ ] The policy states that a deprecated feature keeps working for at least
  two minor releases and is listed in each release's notes until it is
  removed.
- [ ] A deprecated job field or agent option prints a warning naming the
  release that removes it, shown by a test for one deprecated field.

### US-014: Gate every built platform

**Description:** As an adopter on any supported platform, I want each release
tested on that platform before it ships.

**Acceptance Criteria:**

- [ ] The release workflow runs, for each of Linux amd64 and arm64, Darwin
  amd64 and arm64, and Windows amd64: unit tests of the `client`, `drivers`
  and `command` groups, and a smoke test that starts a dev agent, runs one job
  with the `raw_exec` driver, reads its logs and stops it.
- [ ] A release cannot be published when any platform job failed.
- [ ] Linux amd64 and arm64 also run the dynamic host volume end-to-end suite.
- [ ] Linux arm (32-bit) runs `wander version` under emulation; the release
  cannot be published when it fails. The operations runbook states that the
  32-bit build is not tested on that platform.

### US-015: Ship install packages and images

**Description:** As an adopter, I want to install Wander with my platform's
package manager.

**Acceptance Criteria:**

- [ ] Each release publishes `.deb` and `.rpm` packages for Linux amd64, arm and
  arm64 to a signed apt and yum repository, with install commands in the
  documentation.
- [ ] Each release publishes a multi-arch container image to
  `ghcr.io/open-wander/wander` tagged with the version and `latest`.
- [ ] Each release publishes a Homebrew formula for Darwin amd64 and arm64.
- [ ] Every archive, package and image is signed, and the documentation shows
  the verification command. A test downloads the archive of the release and
  verifies it.

### US-016: Publish the documentation site

**Description:** As an adopter, I want documentation I can read without the
source tree.

**Acceptance Criteria:**

- [ ] The site in `site/` is deployed on each release to the project domain.
- [ ] It has at least: install, a getting-started tutorial, migration from
  Nomad 1.6.5, migration with export and push (US-007, US-008), the agent configuration
  reference, the job specification reference, the CLI reference, dynamic host
  volumes, upgrade and rollback, and the security policy.
- [ ] Every CLI command in `wander -h` has a reference page; a CI check fails
  when a command has none.
- [ ] No page reuses inherited `website/` content.

### US-017: Publish governance and maintainer documents

**Description:** As a contributor, I want to know how decisions are made and how
to become a maintainer.

**Acceptance Criteria:**

- [ ] `GOVERNANCE.md` describes the roles (contributor, maintainer, lead), how
  decisions are made, how a maintainer is added or removed, and how releases
  are approved.
- [ ] `MAINTAINERS.md` lists the maintainers and their areas, consistent with
  `CODEOWNERS`.
- [ ] `CONTRIBUTING.md` links both and states the review and merge rules.

### US-018: Publish the 1.x support and security policy

**Description:** As an adopter, I want to know which releases get fixes.

**Acceptance Criteria:**

- [ ] `SECURITY.md` states that security fixes are provided for the latest two
  1.x minor releases, and lists them in a table.
- [ ] The release workflow refuses to publish a patch release for a minor that
  the table lists as unsupported.
- [ ] Every published advisory names the fixed versions of each supported
  minor.

### US-019: Support upgrade and rollback from every earlier release

**Description:** As an operator, I want to upgrade in place and roll back if
something goes wrong.

**Acceptance Criteria:**

- [ ] An automated test starts a three-server cluster on Nomad 1.6.5, upgrades
  it one server at a time to the release candidate with jobs running, and shows
  every job still running and every allocation kept.
- [ ] The same test runs from each Wander release since 0.1.0.
- [ ] The rollback test downgrades the release candidate to the previous minor
  release and shows the cluster healthy, for upgrades that did not use a
  feature introduced in the candidate.
- [ ] The upgrade guide lists the features after which a rollback is not
  possible, such as creating a dynamic host volume.

### US-020: Release 1.0

**Description:** As a maintainer, I want a clear go/no-go rule.

**Acceptance Criteria:**

- [ ] US-001 to US-019 are done.
- [ ] No issue labelled `release-blocker` has been open in the 30 days before
  the 1.0 tag.
- [ ] Each 0.9.x release candidate has run in at least one production
  deployment, run by a maintainer or by a community user, for 14 days with no
  data loss and no unplanned downtime caused by Wander, as reported in a
  public issue.

## 5. Functional requirements

- FR-1: The 1.x compatibility promise (US-012) must be enforced by CI, not only
  written down.
- FR-2: Every new feature in 0.2 to 0.9 must follow the clean-room rule in
  `docs/compatibility-boundary.md`: public documentation and black-box
  behaviour are interface evidence only.
- FR-3: Every release from 0.2 onwards must pass the platform gate of US-014
  before it is published.
- FR-4: The update check (US-009) must be opt-out, must send only the fields of
  `prd-update-check-v1.md`, and must be off in dev mode and test agents.
- FR-5: Release notes must list every user-visible change, every deprecation
  and every behaviour change for jobs migrated from Nomad 1.6.5.

## 6. Non-goals

- Raft snapshot import from Nomad 1.9 or later. Their keyring lives in Raft,
  and reading that format would mean using source under a non-MPL licence.
- Migrating ACL tokens (owner decision 2026-12-14). Operators create new
  tokens on Wander from the list that US-007 exports.
- Features of later Nomad releases beyond US-005 to US-008 and the job
  `secret` block. They are added after 1.0 on demand, each with its own PRD.
- The leader-only usage reporting of `prd-usage-reporting-v2.md`. It follows
  after 1.0.
- A hosted or commercial offering.
- Support for platforms not built today, for example FreeBSD or Windows arm64.

## 7. Technical considerations

- Linux arm (32-bit) has no hosted GitHub runner, and emulation makes the
  driver tests slow. The release workflow therefore only starts the 32-bit
  binary under emulation (question 3).
- The dynamic host volume built-in plugin is disabled on Windows. The Windows
  gate covers the agent, CLI and `raw_exec` only.
- The apt, yum and Homebrew repositories need hosting and a signing key. The
  signing key belongs in the project's secret store, never in the repository.
- The compatibility check of US-012 needs a machine-readable dump of HTTP
  routes, CLI flags and job specification fields from each release. Part of
  this exists in `ui/handlers/route_contract_test.go` and
  `docs/compatibility/dynamic-host-volumes.json`.
- The upgrade test of US-019 runs Nomad 1.6.5 binaries, which is permitted:
  1.6.5 is MPL-2.0.
- Export and push (US-007, US-008) use `filippo.io/age` for encryption. Its
  licence is BSD-3-Clause, which is compatible with MPL-2.0. Wander adds no
  cryptography of its own.

## 8. Success metrics

- The 1.0 tag is published with every acceptance criterion above met.
- An operator outside the maintainer group installs Wander from the
  documentation and runs a job without asking for help, confirmed by at least
  three such reports before 1.0.
- After 1.0, no 1.x minor release breaks a surface covered by the
  compatibility promise.
- Security advisories after 1.0 name a fixed version for both supported minors.

## 9. Open questions

1. Resolved 2026-12-04: `openwander.org` hosts the documentation site and
   the update service. `open-wander.org` is not registered and must not be
   used.
2. Partly resolved 2026-12-16: the apt and yum repositories are hosted on the
   openwander.org infrastructure. How they are hosted, and where the signing
   key is held, is to be agreed with infra.
3. Resolved 2026-12-16: Linux arm (32-bit) is built and shipped but not tested
   on that platform. The release workflow runs `wander version` from the
   32-bit archive under emulation, and the operations runbook says the build
   is not tested on that platform.
4. Resolved 2026-12-16: export and push (US-007, US-008) live in the
   `wander` binary as `wander operator migrate`. A separate binary would need
   its own signing, notarisation, packages and cask. The command reuses the
   `api` package and has the same version as the cluster it pushes to. The only
   new dependency is `filippo.io/age` (BSD-3-Clause).
5. Resolved 2026-12-16: the unknown-field warnings of US-006 stay warnings by
   default, also in later major releases. They exist so that job files from
   later Nomad releases still register. Errors are opt-in per agent with the
   agent option in US-006.
6. Does the Terraform/OpenTofu provider need to be published before 1.0, or is
   a tagged pre-release with acceptance tests enough? No provider exists yet
   (2026-12-16). The plan is to ask the Ramble project how they built and
   published theirs and follow the same approach. HashiCorp provider source
   stays out of bounds.
7. What is the governance model: lead maintainer, or a maintainer council with
   votes? To be decided.
8. Should block-device dynamic host volumes (plugins that create and attach a
   block device, raw device mounts in the drivers, and scheduler support for the
   `block-device` attachment mode) be part of 1.0, or a release after it? Today
   Wander rejects `block-device` at job validation. It needs its own PRD either
   way. Size estimate (2026-12-16): about five to seven tasks. Wander has no
   client code that hands a raw device to a task, not even for CSI, so the
   `docker` and `exec` drivers need device passthrough; it also needs a version
   gate, plugin protocol and scheduler changes, and an access control check.
   Open for an owner decision.
