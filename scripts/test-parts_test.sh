#!/usr/bin/env bash
# name: test-parts-test
# summary: Check that the Windows test parts cover every package once and match the CI matrix.
# effects: read, exec
# parameters: none
# example: bash scripts/test-parts_test.sh
# hash: df7b007fff6be7954ce81559bbf8aa1d526d009661ec0a1e12bec1843dfb3eb2
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/test-parts.sh
fail() { printf '{"error":"%s"}\n' "$1" >&2; exit 1; }
cd "$root"

[[ $(bash "$script" all) == ./... ]] || fail "all is not the whole module"
if bash "$script" nosuch > /dev/null 2>&1; then fail "an unknown part was accepted"; fi
if bash "$script" > /dev/null 2>&1; then fail "a missing part was accepted"; fi

# Sorted and compared whole, so a package named twice fails like a package left out.
parts=$(bash "$script" --list)
covered=""
for part in $parts; do
  pkgs=$(bash "$script" "$part")
  listed=$(go list $pkgs)
  [[ -n "$listed" ]] || fail "part $part has no packages"
  covered+="$listed"$'\n'
done
[[ "$(sort <<< "${covered%$'\n'}")" == "$(go list ./... | sort)" ]] || fail "the parts do not cover every package once"

# A part the workflow does not run would drop its tests on Windows without a failing check.
ci=.github/workflows/ci.yml
matrix=$(sed -n 's/^ *- {os: windows-latest, part: \([^,}]*\).*/\1/p' "$ci")
[[ "$matrix" == "$parts" ]] || fail "ci.yml runs other Windows parts than test-parts.sh lists"
grep -q '^ *- {os: ubuntu-latest, part: all, once: true}$' "$ci" || fail "ci.yml does not run the whole module on Linux"
# vet, build, the plugin step and gofmt run where once is set: Windows needs them exactly once.
[[ $(grep -c '^ *- {os: windows-latest, part: [^}]*, once: true}$' "$ci") == 1 ]] || fail "not exactly one Windows runner has once"
# The step must take its packages from the part, and the required check must compare the result.
for line in 'PART: ${{ matrix.part }}' 'packages=$(bash scripts/test-parts.sh "$PART")' \
  'go test -count=1 -timeout 40m $packages' 'RESULT: ${{ needs.test.result }}' 'test "$RESULT" = success'; do
  grep -qF -- "$line" "$ci" || fail "ci.yml no longer runs each part or checks the result"
done
echo '{"ok":true}'
