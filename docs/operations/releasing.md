# Releasing Wander

This guide is for maintainers. It describes how a Wander release is cut,
how patch releases reach older minor versions, and when a release branch is
removed.

## Branches and tags

- `main` holds the next minor release.
- Each minor version has one release branch, named `release/<major>.<minor>.x`,
  for example `release/0.1.x`. It is created from `main` when the first release
  of that minor version is cut. Every release of that minor version, including
  patch releases, is cut from it.
- Each release is tagged `wander-v<version>`, for example `wander-v0.1.2`. The
  Release workflow creates the tag. Tags are never moved or deleted.
- A release branch is deleted when its minor version is no longer supported.
  Its tags remain.

The supported versions are listed in [SECURITY.md](../../SECURITY.md).

## What the Release workflow does

The Release workflow (`.github/workflows/release.yml`) is started by hand with
one input, the version, for example `0.1.2`. It refuses to run from `main`.
Run it from the release branch of that minor version.

It does the following on the branch it runs from:

1. Sets `Version` in `version/version.go` to the release version and clears
   `VersionPrerelease`.
2. For a stable release, renames the `## UNRELEASED` heading of `CHANGELOG.md`
   to `## <version> (<date>)`. A pre-release, such as `0.2.0-rc.1`, keeps the
   heading open.
3. Commits these changes as "Generate files for <version> release".
4. Sets the version to the next patch with the `dev` pre-release, for example
   `0.1.3-dev`, sets `LAST_RELEASE` in `GNUmakefile` to the new tag, and adds a
   new `## UNRELEASED` heading. It commits this as "Prepare for next release"
   and pushes both commits to the branch.
5. Builds every platform from the first commit and creates a draft GitHub
   release for the tag `wander-v<version>`. A version with a pre-release
   suffix is marked as a pre-release. The macOS archives are in the draft as
   `wander_<version>_darwin_<arch>.unsigned.zip`. The draft has no checksums
   and no tag yet.

The release is published by the second stage, described in
[Sign the macOS archives and publish](#sign-the-macos-archives-and-publish).

The workflow does not write the release notes. They come from the
`.changelog/` entries and must be in `CHANGELOG.md` under `## UNRELEASED`
before the workflow runs.

## Sign the macOS archives and publish

The macOS binaries are signed with a Developer ID and notarised by Apple. The
signing key stays on the Mac that holds it and is never stored in GitHub. That
Mac needs:

- `Developer ID Application: Lance Norman Haig (VC27MNBWFP)` in the login
  Keychain;
- a `notarytool` Keychain profile named `VC27MNBWFP-notary`;
- an authenticated `gh` with write access to `open-wander/wander` and
  `open-wander/homebrew-tap`.

After the Release workflow has finished, run from a checkout of the release
branch:

```bash
make release-darwin VERSION=0.2.2
```

It does the following:

1. Checks that `wander-v<version>` is a draft release.
2. Downloads the two unsigned macOS archives, signs each binary with the
   hardened runtime and a timestamp, and submits it to Apple's notary service.
   It stops unless Apple accepts the binary.
3. Zips each signed binary with the same contents as before and checks the
   archive with `ci/verify-release-archive.sh`.
4. Uploads the signed archives under their final names and deletes the
   unsigned ones from the draft.
5. Starts the Release publish workflow (`.github/workflows/release-publish.yml`)
   from the release branch and waits for it. That workflow checks on macOS that
   each binary is signed by team `VC27MNBWFP` with the hardened runtime and is
   notarised, writes `wander_<version>_SHA256SUMS` over every asset, attests the
   build provenance of every asset and publishes the release, which creates the
   tag.
6. For a stable version, writes `Casks/wander.rb` in `open-wander/homebrew-tap`
   with the new version and checksums and pushes it.

If the Mac is not available and a release cannot wait, run the Release publish
workflow by hand with `unsigned-darwin` set. It publishes the macOS archives
unsigned under their final names. Update the cask by hand afterwards.

## Release notes

Every pull request with a user-visible change adds a file
`.changelog/<pull request number>.txt` with one or more blocks:

````
```release-note:bug
storage: Allow a dynamic host volume to set a minimum capacity without a maximum.
```
````

The block types are `feature`, `improvement`, `bug`, `breaking-change`,
`security` and `note`. Entries start with the area, then state the change in
plain sentences.

A security fix that has an unpublished advisory uses a neutral entry, such as
`ACL fix (<commit>)`, until the advisory is published.

`make changelog` prints the notes for every entry since `LAST_RELEASE`.

## Cut the first release of a minor version

For example, 0.2.0.

1. On `main`, run `make changelog` and add its output under `## UNRELEASED` in
   `CHANGELOG.md` through a pull request.
2. Create `release/0.2.x` from that commit of `main`.
3. Run the Release workflow from `release/0.2.x` with version `0.2.0`.
4. Run `make release-darwin VERSION=0.2.0` on the signing Mac.
5. Check that the GitHub release `wander-v0.2.0` exists, has every platform's
   archive, packages and checksums, and shows the expected notes.
5. Open a pull request from `release/0.2.x` to `main` that brings
   `CHANGELOG.md` and `LAST_RELEASE` up to date. In the same pull request, set
   `Version` on `main` to the next minor version, for example `0.3.0`, with the
   `dev` pre-release, because `main` holds the next minor release and not the
   next patch.

## Cut a patch release

For example, 0.2.1.

1. Merge the fix into `main` first, unless it only applies to the older
   version.
2. Cherry-pick the fix onto a branch from `release/0.2.x` and merge it into
   `release/0.2.x` through a pull request. Keep the `.changelog` entry.
3. On `release/0.2.x`, run `make changelog` and add its output under
   `## UNRELEASED` in `CHANGELOG.md` through a pull request.
4. Run the Release workflow from `release/0.2.x` with version `0.2.1`.
5. Run `make release-darwin VERSION=0.2.1` on the signing Mac.
6. Check the GitHub release as above.
7. Bring the `0.2.1` section of `CHANGELOG.md` to `main` through a pull request.
   `main` keeps its own version.

## Pre-releases

A release candidate, such as `0.9.0-rc.1`, is cut from the release branch of
its minor version in the same way. The workflow marks it as a pre-release,
keeps the `## UNRELEASED` heading open and does not change `LAST_RELEASE`.
`make release-darwin` signs and publishes it and leaves the Homebrew cask
unchanged.

## Security advisories

A fix for a reported vulnerability is prepared in a private repository
security advisory. After the release that contains the fix is published:

1. Set the patched version in the advisory to that release.
2. Publish the advisory.
3. Add the advisory link to the GitHub release notes.

## End of support

When a minor version leaves the supported versions in
[SECURITY.md](../../SECURITY.md), delete its release branch. Its tags and
GitHub releases stay.

## Branch protection

The following settings keep release branches safe and let the workflow run:

- Protect `main` and `release/*` on GitHub: changes arrive through pull requests
  with passing checks.
- Allow the GitHub Actions bot to push to `release/*`, because the Release
  workflow pushes its two commits to the branch it runs from.
- Allow maintainers to create a `release/*` branch. A local pre-push hook that
  refuses pushes to `release/*` blocks creating the branch too. Creating a new
  release branch is the one push that needs it to be skipped
  (`git push --no-verify origin <commit>:refs/heads/release/<major>.<minor>.x`),
  or the branch can be created in the GitHub web interface.
