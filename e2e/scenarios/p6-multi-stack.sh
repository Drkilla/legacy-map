#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
b_port=9081

fresh_service classic >/dev/null || exit 1
rm -rf "$E2E_DIR/traces-b" && mkdir -p "$E2E_DIR/traces-b/classic" "$E2E_DIR/traces-b/classic-log"
(cd "$E2E_DIR" && COMPOSE_PROJECT_NAME=legacy-map-e2e-b TRACE_ROOT=./traces-b CLASSIC_PORT=$b_port docker compose up -d classic >/dev/null 2>&1)
for _ in $(seq 1 60); do curl -s -o /dev/null -m 2 "http://127.0.0.1:$b_port/ping" && break; sleep 1; done
echo "[stacks] $(docker ps --format '{{.Names}}' | grep classic | tr '\n' ' ')"

cd "$E2E_DIR/app" || exit 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/classic --max-chars 3000 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$b_port/cart/7/items/2\",\"method\":\"DELETE\"}"
echo "[stack B trace dir] $(ls "$E2E_DIR/traces-b/classic")"
echo "[stack A trace dir, watched] $(ls "$E2E_DIR/traces/classic" | wc -l) files"
"$bin" serve ../traces/classic ../traces-b/classic </dev/null 2>&1 | head -1

(cd "$E2E_DIR" && COMPOSE_PROJECT_NAME=legacy-map-e2e-b TRACE_ROOT=./traces-b CLASSIC_PORT=$b_port docker compose down >/dev/null 2>&1)
