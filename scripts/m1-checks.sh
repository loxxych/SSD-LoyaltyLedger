#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
mode=${1:-}
case "$mode" in tests|sast|secrets) ;; *) printf 'Usage: bash scripts/m1-checks.sh tests|sast|secrets\n' >&2; exit 2;; esac
out="evidence/m1/$mode"
mkdir -p "$out"
# Reset only this mode's known outputs; an earlier PASS must not survive a rerun.
rm -f "$out"/metadata.json "$out"/test-summary.json "$out"/tests.json "$out"/coverage.out "$out"/gosec.json "$out"/gitleaks-dir.json "$out"/gitleaks-history.json
python3 scripts/m1-metadata.py begin "$mode" "$out"
stage=''
finish() {
  local rc=$?
  trap - EXIT
  if [[ -n "$stage" ]]; then rm -rf -- "$stage"; fi
  local result=0
  python3 scripts/m1-metadata.py finish "$out" "$rc" || result=$?
  exit "$result"
}
trap finish EXIT
run_check() {
  local label=$1 output=$2 rc=0
  shift 2
  "$@" > "$out/$output" 2> "$out/$label.stderr.log" || rc=$?
  python3 scripts/m1-metadata.py record "$out" "$label" "$rc" "$@"
}
case "$mode" in
  tests)
    : "${TEST_DATABASE_URL:?Set TEST_DATABASE_URL to a dedicated PostgreSQL database}"
    export REQUIRE_POSTGRES_TESTS=1
    run_check dependencies dependencies.log go mod download
    run_check tests tests.json go test -race -count=1 -timeout=15m -json -coverprofile="$out/coverage.out" ./...
    run_check vet vet.log go vet ./...
    run_check build build.log go build ./...
    ;;
  sast)
    run_check dependencies dependencies.log go mod download
    run_check gosec gosec.stdout.log gosec -track-suppressions -fmt=json -out="$out/gosec.json" ./...
    ;;
  secrets)
    git rev-parse --show-toplevel > /dev/null
    if [[ $(git rev-parse --is-shallow-repository) != false ]]; then
      printf 'Full history required: git fetch --unshallow before scanning.\n' >&2
      exit 2
    fi
    stage=$(mktemp -d)
    python3 scripts/m1-metadata.py stage "$stage"
    run_check gitleaks-dir gitleaks-dir.stdout.log gitleaks dir "$stage" --config=.gitleaks.toml --redact=100 --exit-code=10 --report-format=json --report-path="$out/gitleaks-dir.json"
    run_check gitleaks-history gitleaks-history.stdout.log gitleaks git . --log-opts=--all --config=.gitleaks.toml --redact=100 --exit-code=10 --report-format=json --report-path="$out/gitleaks-history.json"
    ;;
esac
