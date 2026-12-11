#!/usr/bin/env bash
# name: docs-only-test
# summary: Check which changed-file lists CI treats as documentation only.
# effects: read, exec
# parameters: none
# example: bash scripts/docs-only_test.sh
# hash: 5d5bcdd8f0e5d85035d52f57cec9b4cb436cf8e7f8bce65371d59b5d4801c04a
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
echo '{"ok":true}'
