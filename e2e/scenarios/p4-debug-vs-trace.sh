#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

image="legacy-map-e2e-php:${XDEBUG_FROM}"
port=8084

run_case() {
    local label="$1" ini="$2" mode="$3" env_session="$4"
    shift 4
    local dir="$E2E_DIR/traces/p4"
    rm -rf "$dir" && mkdir -p "$dir/traces" "$dir/log"
    docker rm -f lm-p4 >/dev/null 2>&1
    local extra=()
    [ -n "$env_session" ] && extra+=(-e "XDEBUG_SESSION=$env_session")
    local frankenphp_config=""
    [ "$mode" = "worker" ] && frankenphp_config="worker ./public/index.php 1"
    docker run -d --name lm-p4 -p "$port:80" -e SERVER_NAME=:80 -e APP_ENV=dev \
        -e FRANKENPHP_CONFIG="$frankenphp_config" "${extra[@]}" \
        -v "$E2E_DIR/app:/app" -v "$E2E_DIR/docker/ini/$ini:/usr/local/etc/php/conf.d/99-xdebug-e2e.ini:ro" \
        -v "$dir/traces:/tmp/xdebug-traces" -v "$dir/log:/tmp/xdebug-log" "$image" >/dev/null
    for _ in $(seq 1 60); do
        curl -s -o /dev/null -m 2 "http://127.0.0.1:$port/.well-known/none" && break
        sleep 1
    done
    rm -f "$dir"/traces/*
    docker exec lm-p4 sh -c '[ ! -f /tmp/xdebug-log/xdebug.log ] || : > /tmp/xdebug-log/xdebug.log'
    for req in "$@"; do
        case "$req" in
            plain) curl -s -o /dev/null "http://127.0.0.1:$port/ping" ;;
            trace) curl -s -o /dev/null "http://127.0.0.1:$port/ping?XDEBUG_TRACE=1" ;;
            session) curl -s -o /dev/null --cookie "XDEBUG_SESSION=PHPSTORM" "http://127.0.0.1:$port/ping" ;;
        esac
    done
    sleep 1
    printf '%-58s requests=%-22s trace_files=%s debug_connect_attempts=%s\n' "$label" "$*" \
        "$(find "$dir/traces" -name '*.xt' | wc -l)" \
        "$(cat "$dir/log/xdebug.log" 2>/dev/null | grep -c 'Connecting to configured address')"
    docker rm -f lm-p4 >/dev/null 2>&1
}

run_case "classic, trigger, mode=debug,trace" trigger.ini classic "" plain trace session
run_case "classic, trigger, only XDEBUG_TRACE" trigger.ini classic "" trace
run_case "classic, trigger, only XDEBUG_SESSION cookie" trigger.ini classic "" session
run_case "classic, yes (debug always on), no trigger" always-on.ini classic "" plain
run_case "classic, trigger + env XDEBUG_SESSION, no trigger" trigger.ini classic PHPSTORM plain
run_case "classic, trigger + env XDEBUG_SESSION, XDEBUG_TRACE" trigger.ini classic PHPSTORM trace
run_case "worker, trigger, no trigger" trigger.ini worker "" plain
run_case "worker, trigger, XDEBUG_TRACE" trigger.ini worker "" trace
