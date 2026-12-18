#!/usr/bin/env bash
# Runs a go test command and, when it fails, reports the failing tests and
# their messages as one error annotation. Annotations show on the run page
# and through the public API without signing in, unlike the job log.
#
# usage: .github/scripts/go-test-annotate.sh go test [flags] [packages]
set -uo pipefail

log=$(mktemp)
"$@" 2>&1 | tee "$log"
status=${PIPESTATUS[0]}
if [ "$status" -ne 0 ]; then
  # Failing tests, their t.Error/t.Fatal lines, panics, data races and
  # build errors; at most 60 lines, newline-escaped for the annotation.
  summary=$(grep -E '^[[:space:]]*--- FAIL|^FAIL|_test\.go:[0-9]+:|^panic:|WARNING: DATA RACE|^#|\.go:[0-9]+:[0-9]+:' "$log" \
    | head -n 60 \
    | sed -e 's/%/%25/g' -e 's/\r/%0D/g' \
    | awk 'BEGIN { ORS = "%0A" } { print }')
  echo "::error title=go test failed::${summary:-no failing test lines found; see the job log}"
fi
rm -f "$log"
exit "$status"
