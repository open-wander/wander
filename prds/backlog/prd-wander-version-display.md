# PRD: Show the Wander version, not 1.6.5, wherever people read a version

Status: research draft, 2026-12-19. Target release: 0.3.0. Not imported into TASKS.md.
Follow-up for 0.4.0: [prd-retire-compatibility-version.md](prd-retire-compatibility-version.md).

## 1. Introduction

Every Wander agent advertises two versions:

| Value | Where it lives | Current value |
|---|---|---|
| Nomad API compatibility version | `version.ClusterCompatibilityVersion`; the client attribute `nomad.version`; the server serf tag `build`; `NodeListStub.Version` | `1.6.5` |
| Wander release | `version.Version` plus prerelease; the client attribute `wander.version` (#301); the server serf tag `wander_version`; `NodeListStub.WanderVersion` | for example `0.3.0-dev` |

The compatibility version exists for inherited feature gates and job constraints. People still see it as "the version", though, and after a cluster upgrade nothing they read tells them which Wander release is running. #301 and #303 fixed the web UI. The CLI and the docs still show 1.6.5 as the version.

Wander has moved on from Nomad 1.6.5. This PRD removes 1.6.5 from every place a person reads a version, and shows the Wander release instead. The protocol is not changed: gates, constraints, serf tags, client attributes and API fields keep their values. The follow-up PRD for 0.4.0 stops every gate reading the compatibility version. The fields themselves stay at 1.6.5 for good, because the API is not broken.

## 2. Goals

- G-1: No CLI command prints 1.6.5 in a column or field labelled as a version or build, except in raw tag and attribute listings.
- G-2: Every CLI view that names an agent's version shows the Wander release, or `unknown` when the agent does not report one.
- G-3: Docs and help text describe `nomad.version`, the `build` tag and `NodeListStub.Version` as the Nomad API compatibility version, and mark showing them as a version as deprecated.
- G-4: No new feature gate checks the compatibility version.

## 3. User stories

### US-001: `server members` shows the Wander release
**Description:** As an operator, I want `wander server members` to show which Wander release each server runs, so that I can follow a rolling upgrade.

**Acceptance criteria:**
- [ ] The default output header is `Name|Address|Port|Status|Leader|Raft Version|Wander Version|Datacenter|Region`. The `Build` column is gone.
- [ ] A member with tags `build=1.6.5` and `wander_version=0.3.0-dev` prints `0.3.0-dev` in the Wander Version column, and the string `1.6.5` does not appear in that row.
- [ ] A member without a `wander_version` tag, or with an empty one, prints `unknown`.
- [ ] `-verbose` prints the same Wander Version column in place of Build, and its Tags column still contains `build=1.6.5` unchanged.
- [ ] `-json` and `-t` output are unchanged: they render the API objects.

### US-002: `node status` shows the Wander release
**Description:** As an operator, I want `wander node status` to show each client's Wander release.

**Acceptance criteria:**
- [ ] In the list view with `-verbose`, the `Version` column becomes `Wander Version` and prints `NodeListStub.WanderVersion`. A node stub with `Version=1.6.5` and `WanderVersion=0.3.0-dev` prints `0.3.0-dev`, and `1.6.5` does not appear in that row.
- [ ] A stub with an empty `WanderVersion` prints `unknown`.
- [ ] Every other place in `node status`, including the single-node view, that prints `node.Version` or the `nomad.version` attribute under a version label instead prints the Wander release (`wander.version`) with the same `unknown` fallback.
- [ ] The attribute listing (`-verbose` single-node view) still lists `nomad.version = 1.6.5` and `wander.version = 0.3.0-dev` unchanged.
- [ ] `-json` and `-t` output are unchanged.

### US-003: `operator debug` labels servers with the Wander release
**Description:** As an operator reading a debug bundle, I want each server labelled with its Wander release.

**Acceptance criteria:**
- [ ] When `operator debug` records a server's version from the members list, it uses the `wander_version` tag, and falls back to `unknown`. A member with `build=1.6.5` and `wander_version=0.3.0-dev` is recorded as `0.3.0-dev`.
- [ ] The raw member list written into the bundle is unchanged.

### US-004: One shared helper for the CLI
**Description:** As a maintainer, I want one place that turns an agent's tags or attributes into the displayed Wander release.

**Acceptance criteria:**
- [ ] One function in the `command` package (or a helper package it already imports) returns the Wander release for a server member and for a node stub, with `unknown` for a missing or empty value. US-001 to US-003 use it.
- [ ] It has a table-driven test covering a release, a prerelease, a missing tag and an empty tag.
- [ ] The `wander_version` tag name and the `unknown` placeholder are not repeated as literals in the command files.

### US-005: Docs and help text
**Description:** As a reader of the docs, I want to know which version field means what.

**Acceptance criteria:**
- [ ] `docs/compatibility-boundary.md` describes `nomad.version`, the `build` tag and `NodeListStub.Version` as the Nomad API compatibility version (1.6.5), kept for inherited gates, job constraints and API clients. It says that showing them as the agent's version is deprecated, and names `wander.version`, `wander_version` and `WanderVersion` as the Wander release.
- [ ] Help text for `server members` and `node status` names the new column as the Wander release.
- [ ] The site's CLI and upgrade docs (if they show example `server members` or `node status` output) show the new column.
- [ ] A grep for `Build` and `1.6.5` in `command/*.go` help strings finds no text that presents 1.6.5 as the agent's version.

### US-006: Rule for new feature gates
**Description:** As a maintainer, I want new Wander features gated on the Wander release only.

**Acceptance criteria:**
- [ ] AGENTS.md, under "Rules for changes", says new version gates use `ServersMeetMinimumWanderVersion` (servers) or the `wander.version` attribute (clients), and never `ServersMeetMinimumVersion`, the `build` tag or `nomad.version`.

### US-007: Release note
**Acceptance criteria:**
- [ ] `.changelog/<PR>.txt` has a `release-note:deprecation` block. It says the CLI now shows the Wander release in place of the Nomad API compatibility version, and that the compatibility version (`nomad.version`, `build`, API `Version`) is deprecated as a display value and stays 1.6.5.
- [ ] A `release-note:improvement` (or `breaking-change`, see open question 1) block names the renamed `server members` and `node status` columns.

## 4. Functional requirements

- FR-1: The CLI shows the Wander release wherever it labels a value as an agent's version or build.
- FR-2: Missing or empty Wander release shows as `unknown`, the same word the UI uses.
- FR-3: Raw tag and attribute listings, `-json` and `-t` output, the HTTP API, serf tags, client attributes and Raft state are not changed.
- FR-4: `NodeListStub.Version` and `/v1/nodes` `Version` stay `1.6.5`. They are frozen compatibility fields (owner decision, 2026-12-19).
- FR-5: `helper/migrate/export.go` keeps reading the `build` tag as a fallback source version. It describes the source cluster, which may be Nomad.
- FR-6: Every changed command has tests that assert the new column and the absence of `1.6.5` in it.

## 5. Non-goals

- Changing the value of `nomad.version`, the `build` tag, `NodeListStub.Version` or `version.ClusterCompatibilityVersion`. They stay at 1.6.5.
- Moving existing `ServersMeetMinimumVersion` gates or scheduler checks (0.4.0 PRD).
- Version-aware sorting in the UI (separate follow-up).
- The UI, already done in #301 and #303.

## 6. Technical considerations

- Code locations: `command/server_members.go:160-200` (Build column, default and verbose), `command/node_status.go:260-281` (Version column), `command/operator_debug.go:1955-1968` (server version label; the Raft v3 branch reads a `version` tag that Wander servers may not set, so check what it records).
- The UI helper `components.WanderVersionOrUnknown` lives in `ui/`, and `command` must not import `ui`. Put the CLI helper in `command` or a small `helper/` package, and consider having the UI use it too.
- The `wander_version` tag constant in `nomad/util.go` is unexported. Exporting it from a light package (for example `version`) would let `command`, `ui` and `nomad` share one name.
- Scripts that parse the `Build` column of `server members` will break. That is why the change is release-noted.

## 7. Success metrics

- On a test cluster after upgrading to 0.3.0: `wander server members` and `wander node status -verbose` print `0.3.0` and no 1.6.5 outside raw tags and attributes.
- `grep -rn 'Tags\["build"\]' command/` finds only the migrate fallback and tag listings.

## 8. Open questions

1. Is renaming the `Build` column a breaking change for 0.3.0 release notes, or an improvement? Recommended: `breaking-change`, because scripts may parse it.
2. Should `server members` keep a hidden `-compat` column or flag for the compatibility version? Recommended: no, `-verbose` tags already show it.
