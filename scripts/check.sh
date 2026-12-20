#!/usr/bin/env bash
# name: check
# summary: Run the check skill commands in order, stopping on failure.
# effects: read, write-workspace, exec
# parameters: --list:bool=false
# example: bash scripts/check_test.sh
# hash: 268fc3cf0568852a9e2c1a26d12a0bc8a181f43e6a4d9259823751d5b2f67c4b
set -euo pipefail
cd "$(dirname "$0")/.."
if (( $# > 1 )) || [[ ${1:-} != '' && ${1:-} != --list ]]; then
  printf '{"error":"usage: check.sh [--list]"}\n' >&2
  exit 2
fi
steps=$(awk '/^```bash$/ && !done {inside=1; next} inside && /^```$/ {inside=0; done=1} inside && NF' .claude/skills/check/SKILL.md)
if [[ -z $steps ]]; then
  printf '{"error":"check skill has no steps"}\n' >&2
  exit 1
fi
if [[ ${1:-} == --list ]]; then printf '%s\n' "$steps"; exit 0; fi
log=$(mktemp)
trap 'rm -f "$log"' EXIT
number=0
while IFS= read -r step; do
  number=$((number + 1))
  if bash -c "$step" < /dev/null > "$log" 2>&1; then
    printf '{"step":%d,"result":"passed"}\n' "$number"
  else
    printf '{"error":"check step failed","step":%d}\n' "$number" >&2
    # An early package's failure scrolls out of the tail behind the packages that pass after it.
    grep -aE '^(FAIL|--- FAIL|panic:)' "$log" | head -n 40 >&2 || true
    tail -c 2000 "$log" >&2
    exit 1
  fi
done <<< "$steps"
