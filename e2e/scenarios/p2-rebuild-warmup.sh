#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
fresh_service classic >/dev/null || exit 1
port="$(port_of classic)"
cd "$E2E_DIR/app" || exit 1

summary() {
    python3 -c '
import json, sys
text = sys.stdin.read()
body = text.partition("\n")[2].split("\n=== legacy-map stderr")[0]
try:
    r = json.loads(body)
except Exception:
    print("  unparsable:", body[:300]); sys.exit()
t = r.get("trace", r)
print("  raw calls:", t["total_calls_raw"], "| container_rebuild:", t.get("container_rebuild"), "| warnings:", [w[:90] for w in t.get("warnings") or []])'
}

echo "== (1) trigger_trace after a Kernel.php change, warmup=false"
sleep 1; touch "$E2E_DIR/app/src/Kernel.php"; sleep 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/classic --max-chars 100000000 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$port/cart/7/items/2\",\"method\":\"DELETE\",\"warmup\":false}" | summary

echo "== (2) trigger_trace after a Kernel.php change, default (untraced HEAD warm-up)"
sleep 1; touch "$E2E_DIR/app/src/Kernel.php"; sleep 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/classic --max-chars 100000000 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$port/cart/7/items/2\",\"method\":\"DELETE\"}" | summary

echo "== (3) legacy-map run after a Kernel.php change, --warmup=none"
sleep 1; touch "$E2E_DIR/app/src/Kernel.php"; sleep 1
"$bin" run --compose-service classic --trace-dir ../traces/classic --warmup=none -- php bin/console app:cart:recalculate 7 2>"$E2E_DIR/out/p2-run-nowarm.err" | { printf '=== run\n'; cat; } | summary
grep -h "⚠" "$E2E_DIR/out/p2-run-nowarm.err" | cut -c1-120 | sed 's/^/  stderr: /'

echo "== (4) legacy-map run after a Kernel.php change, default (cache:warmup first)"
sleep 1; touch "$E2E_DIR/app/src/Kernel.php"; sleep 1
"$bin" run --compose-service classic --trace-dir ../traces/classic -- php bin/console app:cart:recalculate 7 2>"$E2E_DIR/out/p2-run-warm.err" | { printf '=== run\n'; cat; } | summary
grep -h "warm-up\|⚠" "$E2E_DIR/out/p2-run-warm.err" | cut -c1-120 | sed 's/^/  stderr: /'
