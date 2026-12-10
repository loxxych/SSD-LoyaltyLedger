#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 ]]; then
  echo "Usage: bash scripts/sca.sh OUTPUT_DIR (run from the Go module root)" >&2
  exit 2
fi

output_dir=$1
mkdir -p "$output_dir"
scanner_dir=$(mktemp -d)
trap 'rm -rf -- "$scanner_dir"' EXIT

scanner_version=v1.10.0
database=https://vuln.go.dev
toolchain=go1.26.12
GOBIN="$scanner_dir" GOTOOLCHAIN="$toolchain" \
  go install "golang.org/x/vuln/cmd/govulncheck@$scanner_version"
scanner="$scanner_dir/govulncheck"

export GOTOOLCHAIN="$toolchain" GOOS=linux GOARCH=arm64 CGO_ENABLED=0
revision=${SCA_REVISION:-$(git rev-parse HEAD)}
{
  printf 'Source SHA: %s\n' "$revision"
  if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    printf 'Tracked changes (empty for a clean snapshot):\n'
    git status --porcelain --untracked-files=no
  fi
  printf 'Target: %s/%s CGO_ENABLED=%s\n' "$GOOS" "$GOARCH" "$CGO_ENABLED"
  go version
  printf 'Scanner: govulncheck %s\nDatabase: %s\n' "$scanner_version" "$database"
} > "$output_dir/run.txt"

go list -m all > "$output_dir/modules.txt"
go list -deps ./... > "$output_dir/packages.txt"
"$scanner" -db "$database" -format=json ./... > "$output_dir/source.json"

status=0
"$scanner" -db "$database" ./... > "$output_dir/source.txt" || status=$?
cat "$output_dir/source.txt"
printf 'Source scan exit code: %s\n' "$status" | tee -a "$output_dir/run.txt"
exit "$status"
