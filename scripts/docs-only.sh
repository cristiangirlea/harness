#!/usr/bin/env bash
# name: docs-only
# summary: Say whether a NUL-separated list of changed paths is documentation only, so CI can skip the build.
# effects: read
# parameters: paths:nul-list=stdin
# example: bash scripts/docs-only_test.sh
# hash: 09d1c9a54ef67e5061ca1527663c407d09a2d170cd331987f808d6702c1621a6
set -euo pipefail
# Documentation is an allowlist: Markdown at the top level except AGENTS.md, Markdown under docs/
# except docs/plugins.md, images under docs/images/, and the two server READMEs. Other .md files
# can be inputs (the check skill's commands, embedded watch assets, chart templates, and the
# plugin page a test compares with its fixtures). An empty list, or anything unclear, is code.
code=false
files=0
while IFS= read -r -d '' f; do
  files=$((files + 1))
  case "$f" in
    AGENTS.md | docs/plugins.md) code=true ;;
    docs/images/*.png | docs/images/*.svg | docs/images/*.jpg | docs/images/*.jpeg | \
      docs/images/*.gif | docs/images/*.webp) ;;
    docs/*.md | server/README.md | server/deploy/README.md) ;;
    */*) code=true ;;
    *.md) ;;
    *) code=true ;;
  esac
done
if [ "$files" -eq 0 ]; then code=true; fi
echo "{\"code\":$code,\"files\":$files}"
