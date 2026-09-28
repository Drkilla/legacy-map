#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-yes.ini}"
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
fresh_service worker || exit 1
port="$(port_of worker)"
cd "$E2E_DIR/app" || exit 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/worker --max-chars 700 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$port/cart/7/items/2\",\"method\":\"DELETE\"}" \
    --step list_traces '{}'
list_traces worker
f="$(ls "$E2E_DIR"/traces/worker/*.xt)"
echo "entries now in file: $(awk -F'\t' '$3=="0"' "$f" | wc -l); CartController->deleteItem entries: $(grep -c 'CartController->deleteItem' "$f")"
