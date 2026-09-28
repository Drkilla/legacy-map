#!/usr/bin/env bash
set -u

E2E_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export XDEBUG_FROM="${XDEBUG_FROM:-pecl}"
export XDEBUG_INI="${XDEBUG_INI:-octopus-ts2369.ini}"

port_of() {
    case "$1" in
        classic) echo "${CLASSIC_PORT:-8081}" ;;
        worker) echo "${WORKER_PORT:-8082}" ;;
    esac
}

fresh_service() {
    local svc="$1"
    (cd "$E2E_DIR" && docker compose rm -sf "$svc" >/dev/null 2>&1)
    rm -rf "$E2E_DIR/traces/$svc" "$E2E_DIR/traces/$svc-log"
    mkdir -p "$E2E_DIR/traces/$svc" "$E2E_DIR/traces/$svc-log"
    (cd "$E2E_DIR" && docker compose up -d "$svc" >/dev/null 2>&1)
    local port
    port="$(port_of "$svc")"
    for _ in $(seq 1 60); do
        if curl -s -o /dev/null -m 2 "http://127.0.0.1:$port/ping"; then
            echo "[setup] $svc ready on :$port with XDEBUG_INI=$XDEBUG_INI (readiness probe = 1 untriggered GET /ping)"
            return 0
        fi
        sleep 1
    done
    echo "[setup] $svc not ready" >&2
    return 1
}

traced_request() {
    local svc="$1" method="$2" path="$3"
    shift 3
    local port sep
    port="$(port_of "$svc")"
    sep='?'
    [[ "$path" == *\?* ]] && sep='&'
    curl -sS -m 120 -X "$method" \
        --cookie "XDEBUG_TRACE=1" -H "X-Xdebug-Trigger: 1" \
        "$@" "http://127.0.0.1:$port$path${sep}XDEBUG_TRACE=1"
    echo
}

list_traces() {
    local svc="$1"
    echo "[traces/$svc]"
    (cd "$E2E_DIR/traces/$svc" && find . -maxdepth 1 -type f -printf '%10s  %f\n' | sort -k2)
}
