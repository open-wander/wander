# Release Artifact Trust

## Release Contract

The release is built and published in two stages.

The Release workflow builds every platform and creates a draft release:

1. All platform archives and native packages are downloaded into `dist`.
2. Anchore Syft 1.56.0 generates an SPDX JSON SBOM by scanning the canonical
   Linux amd64 release archive, including its Go binary and embedded assets.
   The SBOM is a release asset.
3. A signed attestation binds the Linux amd64 archive to its SPDX SBOM.

After the macOS archives in the draft are signed (see below), the Release
publish workflow binds every downloadable artifact to the release:

4. Every asset of the draft, the SBOM included, is listed in the SHA-256
   manifest, which is published as a release asset.
5. GitHub's `actions/attest` creates signed SLSA build provenance for every
   subject in the checksum manifest.

The action implementations are commit-pinned. GitHub uses a short-lived OIDC
identity and Sigstore certificate for the signatures; no long-lived Wander
signing key is stored in repository secrets.

## Consumer Verification

After downloading an asset, a consumer can check its bytes against the
published manifest and verify its signed provenance:

```sh
sha256sum --check wander_VERSION_SHA256SUMS
gh attestation verify wander_VERSION_linux_amd64.zip \
  --repo open-wander/wander
```

The GitHub attestation record is the approved signing equivalent for preview
releases. A detached-key signing scheme can be added later without replacing
the checksum, SBOM, or provenance contract.

The same GitHub/Sigstore identity is approved for 0.1.0.

From 0.2.2 the macOS binaries are signed with the Developer ID of team
`VC27MNBWFP`, with the hardened runtime and a secure timestamp, and notarised
by Apple. Signing runs on the Mac that holds the identity (`make
release-darwin`), so the Developer ID key is not stored in GitHub. The signed
archives replace the unsigned ones in the draft release. The Release publish
workflow then checks the signature, the team and the notarisation on macOS
before it writes the checksums and attestations, so the provenance covers the
signed archives that are downloaded. Releases up to 0.2.1 have unsigned macOS
binaries.

## Release Gate

Preview `v0.1.0-preview.2`, produced by release workflow run `42356326274` on
November 7, 2026, proves the release-artifact trust contract:

- the SPDX file is a downloadable asset and is listed in the checksum manifest;
- all 14 checksum subjects verify after downloading the published assets;
- both provenance and SBOM attestations verify for the Linux amd64 archive;
- attestation subjects match the published asset digests; and
- the release job retains only the permissions documented by the workflow.

The first preview exposed GitHub's normalization of `~` in native-package asset
names. Publication now normalizes those names before generating checksums,
SBOMs, attestations, and release assets. The second preview independently
verified that every published archive and native package matches the manifest
using its downloadable filename.

Stable `v0.1.0` was published on November 7, 2026 from commit
`171040d011081e9a76d274bca0356ccf748acbff` by workflow run `42393367488`.
All 14 checksum subjects matched GitHub's published asset digests, and
independent verification passed for the metadata provenance, Linux amd64
archive provenance, and SPDX SBOM attestation. The first Linux lifecycle
attempt encountered one transient HTTP 500 after clean-install and rolling
restart checks had passed; the same commit passed the complete rehearsal on
the workflow's failed-job retry before publication.
