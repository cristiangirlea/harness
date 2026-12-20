#!/usr/bin/env bash
# name: check-test
# summary: Check that a failing check step names what failed, even when the log's tail does not.
# effects: read, exec
# parameters: none
# example: bash scripts/check_test.sh
# hash: c30b3a29960eb0b43fef381ad6c55308561f9df393f8b206375569d7d58c3e6a
set -euo pipefail
source=$(cd "$(dirname "$0")" && pwd)/check.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/scripts" "$tmp/.claude/skills/check"
cp "$source" "$tmp/scripts/check.sh"

# A step whose failure lines scroll out of the last 2000 bytes, as an early package's timeout does.
cat > "$tmp/step.sh" <<'EOF'
echo 'ok  	example/first	1.0s'
printf 'a test wrote a \0 byte\n'
echo 'panic: test timed out after 40m0s'
echo '--- FAIL: TestSlow (2400.00s)'
echo 'FAIL	example/batch	2400.1s'
for i in $(seq 1 60); do echo "ok  	example/later$i	0.1s with padding to fill the tail of the log"; done
for i in $(seq 1 80); do echo "FAIL	example/many$i	0.1s"; done
for i in $(seq 1 60); do echo "ok  	example/last$i	0.1s with padding to fill the tail of the log"; done
echo 'FAIL'
exit 1
EOF
printf 'Steps.\n\n```bash\ntrue\nbash step.sh\necho never\n```\n' > "$tmp/.claude/skills/check/SKILL.md"

fail() {
  echo "$1" >&2
  exit 1
}

set +e
out=$(bash "$tmp/scripts/check.sh" 2> "$tmp/err")
code=$?
set -e
err=$(cat "$tmp/err")
[[ $code -eq 1 ]] || fail "want exit 1 for a failing step, got $code"
[[ "$out" == '{"step":1,"result":"passed"}' ]] || fail "want only step 1 passed on stdout, got: $out"
[[ "$err" == *'{"error":"check step failed","step":2}'* ]] || fail "the failing step is not named: $err"
for want in 'panic: test timed out after 40m0s' '--- FAIL: TestSlow (2400.00s)' 'FAIL	example/batch	2400.1s'; do
  [[ "$err" == *"$want"* ]] || fail "the failure output lacks '$want', which is outside the log's tail"
done
[[ "$err" == *'example/last60'* ]] || fail "the log's tail is no longer printed"
[[ "$err" != *'example/later1	'* ]] || fail "passing lines outside the tail are printed"
[[ "$err" != *'example/many70	'* ]] || fail "the failure lines are not capped"
[[ $(grep -c '' "$tmp/err") -lt 120 ]] || fail "the failure output is not capped: $(grep -c '' "$tmp/err") lines"

# A failing step with no such lines prints its tail as before.
printf 'Steps.\n\n```bash\necho plain trouble; exit 3\n```\n' > "$tmp/.claude/skills/check/SKILL.md"
set +e
bash "$tmp/scripts/check.sh" > /dev/null 2> "$tmp/err"
code=$?
set -e
[[ $code -eq 1 ]] || fail "want exit 1 for a failing step, got $code"
[[ $(cat "$tmp/err") == *'plain trouble'* ]] || fail "the tail of a plain failure is missing: $(cat "$tmp/err")"

[[ $(bash "$source" --list | head -n 1) == 'go vet ./...' ]] || fail "--list no longer prints the steps"
echo '{"ok":true}'
