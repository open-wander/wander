#!/usr/bin/env bash
# Copyright (c) Open Wander contributors.
# SPDX-License-Identifier: MPL-2.0

# -------------------------------------------------------------------------------
# fetch-release.sh -- Downloads and verifies a published Wander binary
#
# Project: Wander
#
# Usage: fetch-release.sh <amd64|arm64> <version> <output dir>
#
# Downloads the release zip for the architecture over https into a fresh
# directory, checks it against the SHA-256 sums pinned in this repository in
# wander_<version>_SHA256SUMS (never against a sums file fetched with the zip),
# unzips it, and confirms the binary is a cgo build, which the exec driver
# needs. A mismatch fails; the binary is never built from source instead.
# -------------------------------------------------------------------------------

set -euo pipefail

readonly arch=${1:?architecture (amd64 or arm64)}
readonly version=${2:?release version}
readonly out=${3:?output directory}
readonly zip="wander_${version}_linux_${arch}.zip"
readonly url="https://github.com/open-wander/wander/releases/download/wander-v${version}/${zip}"
here=$(cd "$(dirname "$0")" && pwd)
readonly here

case "$arch" in
  amd64 | arm64) ;;
  *) echo "unsupported architecture: $arch" >&2; exit 2 ;;
esac

readonly sums="$here/wander_${version}_SHA256SUMS"
[[ -f "$sums" ]] || { echo "no pinned sums for $version" >&2; exit 2; }

# --- a fresh directory, so nothing left over is ever unzipped ---
rm -rf "$out"
mkdir -p "$out/zip" "$out/bin"

curl --proto '=https' --tlsv1.2 -fsSL -o "$out/zip/$zip" "$url"

# --- only the pinned line for this zip is checked ---
grep -F "  $zip" "$sums" > "$out/zip/pinned"
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$out/zip" && sha256sum -c pinned)
else
  (cd "$out/zip" && shasum -a 256 -c pinned)
fi

# --- only the binary: the zip also holds licences with Go sources, which `go
# --- list ./...` would pick up as packages of this module ---
unzip -o -q "$out/zip/$zip" wander -d "$out/bin"
chmod 0755 "$out/bin/wander"

go version -m "$out/bin/wander" | grep -q 'CGO_ENABLED=1' || {
  echo "$zip does not hold a cgo build" >&2
  exit 1
}

# --- a linux binary runs only on a linux host; the test asserts it again ---
if [[ "$(uname -s)" == Linux && "$(uname -m)" == "$([[ $arch == amd64 ]] && echo x86_64 || echo aarch64)" ]]; then
  "$out/bin/wander" version | head -1 | grep -qx "Wander v${version}" || {
    echo "$zip does not report Wander v${version}" >&2
    exit 1
  }
fi
echo "verified $zip"
