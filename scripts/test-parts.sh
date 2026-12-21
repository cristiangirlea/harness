#!/usr/bin/env bash
# name: test-parts
# summary: Name the packages one CI test runner takes, so several Windows runners share the suite.
# effects: read, exec
# parameters: part:string=required
# example: bash scripts/test-parts_test.sh
# hash: 30ff599d6df649a817bc917a1eac7f1907aaaa61d1914d9ebe8f4112b4c96be7
set -euo pipefail
# Directories slow enough on Windows to have a runner each. "rest" is every package outside them,
# so a new package is never left out. Run from the repository root; "--list" names the parts.
alone=(internal/batch scripts)
part=${1-}
case "$part" in
  --list)
    printf '%s\n' "${alone[@]}" rest
    exit 0
    ;;
  all)
    echo ./...
    exit 0
    ;;
  rest) ;;
  *)
    for dir in "${alone[@]}"; do
      if [[ "$part" == "$dir" ]]; then
        echo "./$dir/..."
        exit 0
      fi
    done
    echo '{"error":"unknown part"}' >&2
    exit 2
    ;;
esac
module=$(go list -m)
packages=$(go list ./...)
rest=()
while IFS= read -r pkg; do
  pkg=${pkg%$'\r'}
  rel=${pkg#"$module"}
  rel=${rel#/}
  for dir in "${alone[@]}"; do
    case "$rel" in "$dir" | "$dir"/*) continue 2 ;; esac
  done
  rest+=("./$rel")
done <<< "$packages"
if [[ ${#rest[@]} -eq 0 ]]; then
  echo '{"error":"no packages"}' >&2
  exit 1
fi
printf '%s\n' "${rest[@]}"
