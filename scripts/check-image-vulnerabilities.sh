#!/usr/bin/env bash
set -euo pipefail

report=${1:?Usage: check-image-vulnerabilities.sh GRYPE_JSON}
jq -e '
  .matches as $matches |
  if ($matches | type) != "array" then error("Missing Grype matches") else
    [$matches[] |
      select(.vulnerability.severity == "Critical" or
        (.vulnerability.severity == "High" and .vulnerability.fix.state == "fixed")) |
      {id: .vulnerability.id, package: .artifact.name, severity: .vulnerability.severity}]
    | if length == 0 then true else error("Blocked findings: " + tostring) end
  end' "$report"
