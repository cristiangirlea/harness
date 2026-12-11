#!/usr/bin/env bash
# name: docs-only-test
# summary: Check which changed-file lists CI treats as documentation only.
# effects: read, exec
# parameters: none
# example: bash scripts/docs-only_test.sh
# hash: 2c853edb516c46391c2f7664647ee84abe9a8e544c425ed2d1fa3a5f40cf65bf
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/docs-only.sh

# expect WANT NAME... feeds the names NUL-separated, as git diff -z prints them.
expect() {
  local want=$1 got
  shift
  got=$(if [ $# -gt 0 ]; then printf '%s\0' "$@"; fi | bash "$script")
  if [[ "$got" != *"\"code\":$want"* ]]; then
    echo "want code=$want for [$*], got $got" >&2
    exit 1
  fi
}

expect false README.md
expect false README.md docs/batches.md docs/sub/page.md
expect false server/README.md server/deploy/README.md
expect false docs/images/run-flow.svg docs/images/watch-index.png
expect false docs/images/sub/a.jpg "docs/images/with space.webp" docs/images/b.jpeg docs/images/c.gif
expect true
expect true AGENTS.md
expect true README.md cmd/hrn/main.go
expect true docs/images/run-flow.svg cmd/hrn/main.go
expect true docs/images/x.go
expect true docs/images/sub/x_test.go
expect true docs/images/go.mod
expect true docs/plugins.md
expect true internal/watch/assets/logo.svg
expect true .github/workflows/ci.yml
expect true docs/notes.txt
expect true .claude/skills/check/SKILL.md
expect true internal/watch/assets/x.md
expect false CHANGELOG.md PLAN.md
got=$(printf 'README.md\0cmd/hrn/main.go' | bash "$script")
if [[ "$got" != *'"code":true'* ]]; then
  echo "want code=true for a last name without its NUL, got $got" >&2
  exit 1
fi
echo '{"ok":true}'
