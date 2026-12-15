#!/usr/bin/env bash
# Signs and notarises the macOS archives of a draft Wander release, starts the
# Release publish workflow and, for a stable version, updates the Homebrew cask.
# It runs on the Mac that holds the Developer ID identity and the notarytool
# Keychain profile, so the signing key never leaves that machine.

set -euo pipefail

version=${1:?usage: release-darwin.sh VERSION}
identity="${MACOS_SIGN_IDENTITY:?MACOS_SIGN_IDENTITY is required}"
profile="${MACOS_NOTARY_PROFILE:?MACOS_NOTARY_PROFILE is required}"
gh_cmd=${GH:-gh}
repo=${WANDER_REPO:-open-wander/wander}
tap_repo=${WANDER_TAP_REPO:-open-wander/homebrew-tap}
root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." >/dev/null 2>&1 && pwd)"

if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
  echo "error: version must look like 0.2.2 or 0.3.0-rc.1" >&2
  exit 1
fi
if [[ "$(uname -s)" != Darwin ]]; then
  echo "error: macOS archives must be signed on macOS" >&2
  exit 1
fi
if [[ "${MACOS_NOTARY_SKIP:-0}" == 1 ]]; then
  echo "error: a release is always notarised; unset MACOS_NOTARY_SKIP" >&2
  exit 1
fi
if ! grep -Fq "\"$identity\"" <<<"$(security find-identity -v -p codesigning)"; then
  echo "error: Developer ID identity is unavailable: $identity" >&2
  exit 1
fi
xcrun notarytool history --keychain-profile "$profile" --output-format json >/dev/null

tag="wander-v${version}"
minor=${version%%-*}
minor=${minor%.*}
release_branch="release/${minor}.x"

is_draft=$("$gh_cmd" release view "$tag" --repo "$repo" --json isDraft --jq .isDraft)
if [[ "$is_draft" != true ]]; then
  echo "error: $tag is not a draft release" >&2
  exit 1
fi

work_dir=$(mktemp -d)
trap 'rm -rf "$work_dir"' EXIT

for arch in amd64 arm64; do
  unsigned="wander_${version}_darwin_${arch}.unsigned.zip"
  final="wander_${version}_darwin_${arch}.zip"

  "$gh_cmd" release download "$tag" --repo "$repo" --dir "$work_dir" --pattern "$unsigned"
  unpack="$work_dir/$arch"
  mkdir -p "$unpack"
  unzip -q "$work_dir/$unsigned" -d "$unpack"

  want_arch=$arch
  [[ "$arch" == amd64 ]] && want_arch=x86_64
  if [[ "$(lipo -archs "$unpack/wander")" != "$want_arch" ]]; then
    echo "error: $unsigned does not hold a $want_arch binary" >&2
    exit 1
  fi

  MACOS_SIGN_IDENTITY="$identity" MACOS_NOTARY_PROFILE="$profile" \
    "$root_dir/ci/sign-notarize-macos.sh" "$unpack/wander" "$work_dir/${arch}.notarization.json"

  (cd "$unpack" && zip -q -X -r "$work_dir/$final" .)
  bash "$root_dir/ci/verify-release-archive.sh" "$work_dir/$final" darwin
done

if [[ "$(uname -m)" == arm64 ]]; then
  reported=$("$work_dir/arm64/wander" version | head -n 1)
  if [[ "$reported" != "Wander v${version}" ]]; then
    echo "error: the arm64 binary reports '$reported', expected 'Wander v${version}'" >&2
    exit 1
  fi
fi

for arch in amd64 arm64; do
  "$gh_cmd" release upload "$tag" "$work_dir/wander_${version}_darwin_${arch}.zip" --repo "$repo" --clobber
  "$gh_cmd" release delete-asset "$tag" "wander_${version}_darwin_${arch}.unsigned.zip" --repo "$repo" --yes
done
echo "Uploaded the signed macOS archives to the draft $tag."

before=$("$gh_cmd" run list --repo "$repo" --workflow release-publish.yml --limit 1 --json databaseId --jq '.[0].databaseId // 0')
"$gh_cmd" workflow run release-publish.yml --repo "$repo" --ref "$release_branch" -f version="$version"
run_id=$before
for _ in $(seq 1 30); do
  sleep 5
  run_id=$("$gh_cmd" run list --repo "$repo" --workflow release-publish.yml --limit 1 --json databaseId --jq '.[0].databaseId // 0')
  [[ "$run_id" != "$before" ]] && break
done
if [[ "$run_id" == "$before" ]]; then
  echo "error: the Release publish run did not start; check the Actions page" >&2
  exit 1
fi
"$gh_cmd" run watch "$run_id" --repo "$repo" --exit-status

if [[ "$version" == *-* ]]; then
  echo "$tag is a pre-release; the Homebrew cask is left unchanged."
  exit 0
fi

sums="$work_dir/wander_${version}_SHA256SUMS"
"$gh_cmd" release download "$tag" --repo "$repo" --dir "$work_dir" --pattern "wander_${version}_SHA256SUMS"
sum_of() {
  awk -v f="./wander_${version}_$1.zip" '$2 == f { print $1 }' "$sums"
}
darwin_arm64=$(sum_of darwin_arm64)
darwin_amd64=$(sum_of darwin_amd64)
linux_arm64=$(sum_of linux_arm64)
linux_amd64=$(sum_of linux_amd64)
for s in "$darwin_arm64" "$darwin_amd64" "$linux_arm64" "$linux_amd64"; do
  if [[ ! "$s" =~ ^[0-9a-f]{64}$ ]]; then
    echo "error: $sums is missing an archive the cask needs" >&2
    exit 1
  fi
done

tap_dir="$work_dir/tap"
"$gh_cmd" repo clone "$tap_repo" "$tap_dir" -- --quiet --depth 1
url_base='https://github.com/open-wander/wander/releases/download/wander-v#{version}'
cat >"$tap_dir/Casks/wander.rb" <<EOF
cask "wander" do
  version "${version}"

  on_macos do
    on_arm do
      sha256 "${darwin_arm64}"
      url "${url_base}/wander_#{version}_darwin_arm64.zip"
    end
    on_intel do
      sha256 "${darwin_amd64}"
      url "${url_base}/wander_#{version}_darwin_amd64.zip"
    end
  end
  on_linux do
    on_arm do
      sha256 "${linux_arm64}"
      url "${url_base}/wander_#{version}_linux_arm64.zip"
    end
    on_intel do
      sha256 "${linux_amd64}"
      url "${url_base}/wander_#{version}_linux_amd64.zip"
    end
  end

  name "wander"
  desc "Workload orchestrator: agent, CLI and web UI"
  homepage "https://openwander.org/wander/"

  livecheck do
    url "https://github.com/open-wander/wander"
    regex(/^wander-v(\d+(?:\.\d+)+)\$/i)
    strategy :git
  end

  binary "wander"

  zap :not_required
end
EOF

if git -C "$tap_dir" diff --quiet; then
  echo "The Homebrew cask already points at $version."
  exit 0
fi
git -C "$tap_dir" add Casks/wander.rb
git -C "$tap_dir" commit --quiet --signoff --message "Brew cask update for wander version ${version}"
git -C "$tap_dir" push --quiet origin HEAD
echo "Published $tag and updated the Homebrew cask."
