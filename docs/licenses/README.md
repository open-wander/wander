# Wander 0.1.0 license and provenance inventory

Audit date: 2026-11-07

This is an engineering inventory, not legal advice. It records the evidence
available in this repository and identifies decisions that still require the
project owner or qualified legal review.

## Release scope

The release workflow builds one Wander executable with the `ui` build tag for:

- Linux: `amd64`, `arm`, and `arm64`;
- macOS: `amd64` and `arm64`; and
- Windows: `amd64`.

The executable embeds everything under `ui/static`. The Docker images reuse the
Linux `amd64` or `arm64` executable. Website, screenshot, and browser-test
dependencies are repository tooling and are not part of the release binary.

## Status

**The 0.1.0 engineering license and provenance review is complete.**

| Area | Result | Release effect |
| --- | --- | --- |
| Project source | Root license is MPL-2.0; 2,249 tracked files carry an explicit MPL-2.0 SPDX marker. The project owner approved the exact source baseline, exclusions, and independently developed UI provenance on 2026-11-07. | Approved for the 0.1.0 release record. |
| Historical boundary | `v1.6.5` is the exact ancestor at `a7cfff372cd52b02232a02bd3ffb5e5d35f88a0f`. It contains 45 BUSL-1.1 files: 37 in the former UI and 8 elsewhere. All were removed by explicit reverts before the replacement UI began. | Exact excluded paths are recorded in `baseline-busl-exclusions.txt`. |
| Current tree | No current implementation file contains a BUSL marker. | Marker check passes, but marker absence alone is not provenance proof. |
| Go release dependencies | Representative scans cover the identical module closures for all release architectures: 293 third-party modules, 305 scanner records, and 1 manually classified omission across Linux, macOS, and Windows. The requested BUSL-1.1 Vault Kubernetes auth module is replaced by its source-identical MPL-2.0 predecessor. | The CI boundary check pins the resolved replacement. |
| Browser runtime assets | Alpine CSP 3.15.4, htmx 2.0.8, xterm 5.5.0, and xterm addon-fit 0.10.0 have exact version/hash evidence. | Notices are retained here and shipped in archives, containers, and native packages. |
| UI build dependencies | Ten locked packages, all declaring MIT. | They build embedded Alpine/Tailwind output; see `npm-release-packages.csv`. |
| Test-only UI dependencies | Seven locked packages: four Apache-2.0 and three MIT. | Not shipped; recorded below for repository hygiene. |
| Website and legacy tooling | Separate and not shipped in the executable. Several inherited lockfiles are too old to carry reliable license metadata. | Audit separately before publishing those artifacts; not a Wander binary blocker. |

## Exact candidate source boundary

The candidate inherited source set is defined reproducibly as all 5,299 paths
and Git blobs in commit `a7cfff372cd52b02232a02bd3ffb5e5d35f88a0f`
(`v1.6.5`) **minus** the 45 paths in `baseline-busl-exclusions.txt`. This leaves
5,254 approved baseline paths. The
commit object fixes the exact content and the exclusion file fixes the exact
mixed-license removals without duplicating thousands of Git blob identifiers
in documentation.

The candidate set becomes an allowed source manifest only after project-owner
review. Files without an explicit marker, generated files, later modifications,
and new Wander files still require the non-marker provenance process.

## Remediated blocker: compiled BUSL dependency

The release package closure imports a module requested as:

`github.com/hashicorp/vault/api/auth/kubernetes@v0.5.0`

Its distributed `LICENSE` identifies Vault 1.15.0 under the Business Source
License 1.1. Wander now resolves that request to the source-identical
MPL-2.0 `v0.4.1` release. The import path is:

`client/allocrunner/taskrunner/template` -> `consul-template/dependency` ->
`vault/api/auth/kubernetes`.

The repository-only marker check could not see licenses in the Go module cache,
which is why this was previously missed. The CI boundary check now verifies
that the effective version is `v0.4.1`, preventing an upgrade back across the
BUSL boundary. The replacement does not enable the optional authentication
path: Wander continues to supply task-scoped Vault tokens to consul-template.

## Source header coverage

The current tracked tree has 4,284 files. Explicit MPL-2.0 SPDX coverage for
the main implementation-oriented extensions is:

| Extension | Tracked | Explicit MPL-2.0 SPDX |
| --- | ---: | ---: |
| Go | 1,857 | 1,763 |
| JavaScript | 29 | 10 |
| TypeScript | 15 | 0 |
| Templ | 119 | 0 |
| CSS | 2 | 0 |
| shell | 57 | 49 |
| HCL | 201 | 190 |
| protobuf | 10 | 10 |

The root MPL-2.0 license may cover project files without per-file markers, but
that is not evidence of who authored them or what inputs were used. In
particular, the replacement Templ UI and its generated Go files need the
project-owner non-marker provenance review described in `release-review.md`.

## Manual review records

Automated classifiers need the following corrections or qualifications:

- `kernel.org/pub/linux/libs/security/libcap/psx@v1.2.66` was reported as
  GPL-2.0. Its `License` expressly offers a choice of BSD-3-Clause or GPL-2.0;
  Wander selects BSD-3-Clause. The complete notice must be retained.
- `github.com/hashicorp/vic@v1.5.1-0.20190403131502-bbfe86ec9443` was reported
  as AFL-2.0 because its aggregate VMware notice contains AFL terms for an
  unrelated operating-system component. The imported `pkg/vsphere/tags` files
  carry Apache-2.0 headers and the module's top-level work is Apache-2.0.
- The Google `go-licenses` scan omitted Vault Kubernetes auth. The permanent
  CSV adds it as an explicitly marked manual record and must be read with this
  document. It is manually classified from the effective `v0.4.1`
  replacement's MPL-2.0 license.
- `github.com/tj/go-spin@v1.1.0` was removed from the compiled closure because
  its module archive omitted a complete license notice. Wander now provides
  the deployment-status spinner directly without importing go-glint's spinner
  component. This also removes the component package's otherwise-unused
  progress-bar dependencies, `github.com/cheggaaa/pb/v3` and
  `github.com/VividCortex/ewma`.

## Evidence files

- `go-release-modules.csv`: exact module versions, replacements, and release
  target membership for the compiled dependency union.
- `go-release-packages.csv`: package-level scanner output, license source URL,
  detected SPDX identifier, manual omissions, and release OS scope.
- `npm-release-packages.csv`: locked packages used to build the embedded UI.
- `browser-assets.md`: exact browser asset provenance and hashes.
- `baseline-busl-exclusions.txt`: all 45 BUSL-marked paths in the exact
  `v1.6.5` behavioral baseline.
- `third-party/`: exact retained license texts for vendored browser assets.
- `../plans/license-provenance-audit.md`: Git-history analysis for the source
  boundary and replacement UI.

## Reproduction

The Go package scan used pinned `github.com/google/go-licenses@v1.6.0` against
the root package with `ui` enabled. Linux `amd64`, Linux `arm`, and Linux
`arm64` have the same 292-module third-party closure; both macOS architectures
have the same 273-module closure; Windows `amd64` has 276. Their union is 296.
The CSV is the union of representative Linux, macOS, and Windows package scans.

The complete `go list -m all` graph contains 747 modules, but that graph
includes modules not compiled into the release. It is useful for supply-chain
maintenance and is not mislabeled here as shipped code.

## Release notice delivery

`ci/prepare-release-notices.sh` runs the pinned Go license exporter against the
exact target closure and adds the manually resolved Vault Kubernetes auth
license plus the retained browser notices. Release archives include that
generated tree, `LICENSE.txt`, and `THIRD_PARTY_NOTICES.md` alongside the single
Wander executable. The same material is copied into OCI images at
`/licenses/wander` and native Linux packages at `/usr/share/doc/wander`.

## Release review result

The project owner approved the exact source baseline, the 45 exclusions, and
the independently developed UI provenance record on 2026-11-07. Stable release
commit `171040d011081e9a76d274bca0356ccf748acbff` descends from the approved
preview commit and differs only in the changelog heading and version marker.
Release workflow run `42393367488` rebuilt all targets, shipped the notice
bundle and SBOM, and published verifiable GitHub/Sigstore attestations.

## Added after the 0.1.0 audit

The job page renders the job `ui` block description as Markdown. This added
four Go modules to the release binary, recorded in `go-release-modules.csv` and
`go-release-packages.csv`: `github.com/yuin/goldmark` (MIT),
`github.com/microcosm-cc/bluemonday` (BSD-3-Clause), `github.com/aymerick/douceur`
(MIT) and `github.com/gorilla/css` (BSD-3-Clause). The totals above are the
audited 0.1.0 figures and have not been edited.

`wander operator migrate` encrypts its export file with age. This added two Go
modules to the release binary, recorded in the same files:
`filippo.io/age` v1.4.0 (BSD-3-Clause) and its dependency `filippo.io/hpke`
v0.4.0 (BSD-3-Clause). Both licences were read from the downloaded modules.
BSD-3-Clause is compatible with MPL-2.0; the notices are retained with the
other Go module notices.

The job file parser moved from HashiCorp's 2022 HCL commit to
`github.com/open-wander/hcl/v2` v2.26.0-wander.2, upstream HCL v2.26.0 with the
patches the parser relies on (MPL-2.0). The upgrade replaced four modules with
new major versions under the same licences: `go-textseg` v13 became v15.0.0
and v17.0.1 (MIT), `vmihailenco/msgpack` v4 became v5.3.5 and
`vmihailenco/tagparser` became v2.0.0 (both BSD-2-Clause), and `go-cty` moved
to v1.19.0 (MIT). The licences were read from the downloaded modules.

The update check uses the client package of `github.com/open-wander/updates`
v0.2.0 (MPL-2.0), which replaces `github.com/hashicorp/go-checkpoint` in the
release binary. The change also moved `github.com/dustin/go-humanize` to v1.1.0
and `github.com/mattn/go-isatty` to v0.0.24, both still MIT. The licences were
read from the downloaded modules.

External admission controllers apply RFC 6902 patches with
`github.com/evanphx/json-patch/v5` v5.9.11 (BSD-3-Clause), recorded in
`go-release-modules.csv` and `go-release-packages.csv` along with its only
package outside the module root, `internal/json`. The licence was read from the
downloaded module. BSD-3-Clause is compatible with MPL-2.0; the notice is
retained with the other Go module notices. The same work moved the
`github.com/hashicorp/go-plugin` replacement from `open-wander/go-plugin`
v1.4.10-wander.1 to v1.5.2-wander.1 (MPL-2.0, unchanged), which carries the
same fix on top of the upstream release that has `ClientConfig.SkipHostEnv`,
the setting that keeps the server's own environment out of a controller
process; both files record the new version.
