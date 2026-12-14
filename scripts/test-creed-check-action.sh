#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
check_sh="${repo_root}/.github/actions/creed-check/check.sh"
fixture="${repo_root}/scripts/fixtures/creed-check-action-project"

work="$(mktemp -d "${TMPDIR:-/tmp}/creed-check-action.XXXXXX")"
cleanup() {
  rm -rf "${work}"
}
trap cleanup EXIT

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

hash_tree() {
  ( cd "$1" && find . -type f -print0 | sort -z | xargs -0 sha256sum )
}

mkdir -p "${work}/bin"
cat > "${work}/bin/creed" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
: "${CREED_FAKE_LOG:?}"
{
  printf '%s\n' "$#"
  printf '%s\n' "$@"
} > "${CREED_FAKE_LOG}"
exit "${CREED_FAKE_EXIT:-0}"
EOF
chmod +x "${work}/bin/creed"

mkdir -p "${work}/project"
cp -R "${fixture}/." "${work}/project/"
before="$(hash_tree "${work}/project")"

run_check() {
  local target="$1" log="$2" code="$3"
  local status=0
  (
    cd "${work}/project"
    CREED_CHECK_BIN="${work}/bin/creed" \
      CREED_TARGET="${target}" \
      CREED_FAKE_LOG="${log}" \
      CREED_FAKE_EXIT="${code}" \
      bash "${check_sh}"
  ) || status=$?
  printf '%s' "${status}"
}

# 1. A non-empty target is forwarded as exactly one argv entry.
target='claude; touch PWNED *'
status="$(run_check "${target}" "${work}/forward.log" 0)"
[[ "${status}" == "0" ]] || fail "non-empty target exited ${status}, want 0"
mapfile -t forward < "${work}/forward.log"
[[ "${forward[0]}" == "2" ]] || fail "non-empty target argc ${forward[0]}, want 2"
[[ "${forward[1]}" == "check" ]] || fail "first arg '${forward[1]}', want check"
[[ "${forward[2]}" == "--target=${target}" ]] || fail "target not forwarded as one argument"
[[ ! -e "${work}/project/PWNED" ]] || fail "metacharacter target was evaluated"
printf 'PASS: non-empty target forwarded as one quoted argument\n'

# 2. An empty target is omitted.
status="$(run_check "" "${work}/empty.log" 0)"
[[ "${status}" == "0" ]] || fail "empty target exited ${status}, want 0"
mapfile -t empty < "${work}/empty.log"
[[ "${empty[0]}" == "1" ]] || fail "empty target argc ${empty[0]}, want 1"
[[ "${empty[1]}" == "check" ]] || fail "empty target first arg '${empty[1]}', want check"
printf 'PASS: empty target omitted\n'

# 3. A nonzero check status is preserved.
status="$(run_check "" "${work}/failure.log" 7)"
[[ "${status}" == "7" ]] || fail "nonzero exit ${status}, want 7"
printf 'PASS: nonzero exit status preserved\n'

# 4. Invocations do not change project bytes.
after="$(hash_tree "${work}/project")"
[[ "${before}" == "${after}" ]] || fail "project bytes changed after invocations"
printf 'PASS: project bytes unchanged\n'

printf 'All creed-check action tests passed.\n'
