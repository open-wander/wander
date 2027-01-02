#!/usr/bin/env bash
# Copyright (c) Open Wander contributors.
#
# Run gosec on every Go module in the repository and fail on any finding or on
# any package gosec could not load. gosec exits 0 when a package fails to load,
# so the gate reads the JSON report instead of the exit status. It runs without
# -quiet, because with -quiet gosec writes no report when there are no findings.
#
# A confirmed false positive is marked in the source with
# `#nosec <rule> -- <reason>`; a suppression without a rule or a reason is
# itself a finding. Release builds copy third-party source into
# pkg/*/.release-notices, which is not Wander source and is excluded.
#
# Usage: ci/gosec.sh [gosec-binary]

set -euo pipefail

readonly gosec="${1:-gosec}"
readonly modules=(. admission api tools)

root="$(git rev-parse --show-toplevel)"
report_dir="$(mktemp -d)"
trap 'rm -rf "${report_dir}"' EXIT

status=0
for module in "${modules[@]}"; do
  report="${report_dir}/$(echo "${module}" | tr './' '_-').json"
  (cd "${root}/${module}" && "${gosec}" -fmt json -out "${report}" \
    -exclude-dir=.release-notices \
    -nosec-require-rules -nosec-require-justification ./... >/dev/null 2>&1) || true
  if ! python3 - "${module}" "${report}" <<'EOF'
import json
import sys

module, path = sys.argv[1], sys.argv[2]
try:
    with open(path) as handle:
        report = json.load(handle)
except (OSError, ValueError):
    print("gosec %s: no report was written" % module)
    sys.exit(1)
errors = report.get("Golang errors") or {}
issues = report.get("Issues") or []
for file, problems in sorted(errors.items()):
    for problem in problems:
        print("%s:%s: load error: %s" % (file, problem.get("line"), problem.get("error")))
for issue in issues:
    print("%s:%s: %s %s: %s" % (issue["file"], issue["line"], issue["rule_id"], issue["severity"], issue["details"]))
stats = report.get("Stats") or {}
print("gosec %s: %d file(s), %d finding(s), %d load error(s), %d suppression(s)"
      % (module, stats.get("files", 0), len(issues), len(errors), stats.get("nosec", 0)))
sys.exit(1 if issues or errors else 0)
EOF
  then
    status=1
  fi
done

if [[ "${status}" -ne 0 ]]; then
  echo "gosec: fix the findings or load errors above, or mark a confirmed false positive with \`#nosec <rule> -- <reason>\`." >&2
fi
exit "${status}"
