#!/usr/bin/env bash
set -euo pipefail

image=${M3_IMAGE:-loyaltyledger:ek3-e6aa759}
output=${M3_OUTPUT_DIR:-evidence/m3}
postgres=docker.io/library/postgres@sha256:cc4e2396139bef278ab10859a6c70354cdf388d845381a01ca0aadce12f104c0
zap=ghcr.io/zaproxy/zaproxy@sha256:d0fa70b1d435b883ed66ab97f8b50a5406dc75e9fbaeef80a8884293c8f9437c
prefix=loyalty-m3-$(python3 -c 'import secrets; print(secrets.token_hex(4))')
db=$prefix-db
stub=$prefix-stub
app=$prefix-app
proxy=$prefix-zap

docker image inspect "$image" >/dev/null
mkdir -p "$output"
cleanup() { docker rm -fv "$proxy" "$app" "$stub" "$db" >/dev/null 2>&1 || true; }
trap cleanup EXIT

export M3_ADMIN_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_hex(16))')
export M3_ZAP_API_KEY=$(python3 -c 'import secrets; print(secrets.token_hex(16))')
export M3_OUTPUT_DIR=$output
db_password=$(python3 -c 'import secrets; print(secrets.token_hex(16))')
stub_key=$(python3 -c 'import secrets; print(secrets.token_hex(16))')

wait_ready() {
    local name=$1
    shift
    for ((attempt=0; attempt<45; attempt++)); do
        if "$@" >/dev/null 2>&1; then return; fi
        sleep 1
    done
    printf 'Service did not become ready: %s\n' "$name" >&2
    return 1
}

run_options=(--pull never --network "container:$db")
app_command=(--entrypoint /app/loyaltyledger "$image")
stub_command=(--entrypoint /app/orderstub "$image")
if [[ -n ${M3_QEMU_AARCH64:-} ]]; then
    run_options+=(--platform linux/arm64 --mount "type=bind,source=$M3_QEMU_AARCH64,target=/m3-qemu,readonly")
    app_command=(--entrypoint /m3-qemu "$image" /app/loyaltyledger)
    stub_command=(--entrypoint /m3-qemu "$image" /app/orderstub)
fi

docker run -d --name "$db" --network none --tmpfs /var/lib/postgresql/data \
    -e POSTGRES_DB=ledger -e POSTGRES_USER=ledger -e "POSTGRES_PASSWORD=$db_password" \
    "$postgres" -c listen_addresses=127.0.0.1 >/dev/null
namespace=(nsenter -t "$(docker inspect -f '{{.State.Pid}}' "$db")" -n)
wait_ready PostgreSQL docker exec "$db" pg_isready -h 127.0.0.1 -U ledger -d ledger

docker run -d --name "$stub" "${run_options[@]}" -e "ORDER_SERVICE_API_KEY=$stub_key" \
    "${stub_command[@]}" -addr=127.0.0.1:8081 -fixtures=/app/testdata/orders.json >/dev/null
wait_ready OrderService "${namespace[@]}" curl -fsS http://127.0.0.1:8081/healthz
docker run -d --name "$app" "${run_options[@]}" \
    -e SERVER_HOST=127.0.0.1 -e "DATABASE_URL=postgres://ledger:$db_password@127.0.0.1:5432/ledger?sslmode=disable" \
    -e ORDER_SERVICE_URL=http://127.0.0.1:8081 -e "ORDER_SERVICE_API_KEY=$stub_key" \
    -e ADMIN_LOGIN=m3-admin -e "ADMIN_PASSWORD=$M3_ADMIN_PASSWORD" \
    "${app_command[@]}" >/dev/null
wait_ready LoyaltyLedger "${namespace[@]}" curl -fsS http://127.0.0.1:8080/readyz

docker run -d --name "$proxy" --network "container:$db" "$zap" \
    zap.sh -daemon -host 127.0.0.1 -port 8090 -config "api.key=$M3_ZAP_API_KEY" \
    -config autoupdate.checkOnStart=false -config autoupdate.installAddonUpdates=false \
    -config autoupdate.installScannerRules=false >/dev/null
wait_ready ZAP "${namespace[@]}" curl -fsS -H "X-ZAP-API-Key: $M3_ZAP_API_KEY" \
    http://127.0.0.1:8090/JSON/core/view/version/

"${namespace[@]}" python3 scripts/m3-dast.py
{
    date --iso-8601=seconds
    uname -srmo
    docker version --format 'Docker {{.Server.Version}}'
    python3 --version
    docker exec "$db" postgres --version
    for name in "$app" "$stub" "$db" "$proxy"; do
        docker inspect --format '{{.Config.Image}} {{.Image}} {{.HostConfig.NetworkMode}}' "$name"
    done
    "${namespace[@]}" ip -brief address
    if [[ -n ${M3_QEMU_AARCH64:-} ]]; then "$M3_QEMU_AARCH64" --version; fi
} > "$output/dast-stand.txt"
