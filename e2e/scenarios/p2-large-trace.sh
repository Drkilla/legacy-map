#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
lines_http="${LINES_HTTP:-1900000}"
lines_cli="${LINES_CLI:-3000000}"
scratch="${SCRATCH_DIR:-$E2E_DIR/out}"
mkdir -p "$scratch"

fresh_service classic || exit 1
port="$(port_of classic)"
cd "$E2E_DIR/app" || exit 1

echo "== (1) trigger_trace on a long request (lines=$lines_http)"
sizes="$scratch/p2-large-sizes.txt"
: > "$sizes"
( while :; do find "$E2E_DIR/traces/classic" -maxdepth 1 -name '*.xt' -printf '%s %f\n' >> "$sizes"; sleep 1; done ) &
sampler=$!
python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/classic --max-chars 400 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$port/catalog/prices?lines=$lines_http\",\"method\":\"GET\",\"timeout\":120}" \
    --step sleep 60 --step list_traces '{}'
kill "$sampler"
echo "largest raw .xt seen while serve was running: $(sort -n "$sizes" | tail -1)"
echo "after serve: raw .xt left: $(find "$E2E_DIR/traces/classic" -maxdepth 1 -name '*.xt' | wc -l); masked artifacts: $(find "$E2E_DIR/traces/classic/.legacy-map/artifacts" -name '*.json' | wc -l) ($(du -b "$E2E_DIR/traces/classic/.legacy-map/artifacts" | cut -f1) bytes)"
rm -f "$E2E_DIR"/traces/classic/*.xt

echo "== (2) dev container rebuild inside the traced request"
traced_request classic DELETE /cart/7/items/2 >/dev/null
touch "$E2E_DIR/app/src/Kernel.php"
sleep 1
traced_request classic DELETE /cart/7/items/2 >/dev/null
sleep 1
(cd "$E2E_DIR/traces/classic" && for f in $(ls -tr); do printf '%12s bytes  %8s entries  %s\n' "$(stat -c %s "$f")" "$(awk -F'\t' '$3=="0"' "$f" | wc -l)" "$f"; done)
rm -f "$E2E_DIR"/traces/classic/*.xt

echo "== (3) parser time/RSS: framework-heavy CLI trace (cache:clear)"
(cd "$E2E_DIR" && docker compose exec -T -e XDEBUG_MODE=trace -e XDEBUG_TRIGGER=1 classic php bin/console cache:clear >/dev/null 2>&1)
f="$(ls "$E2E_DIR"/traces/classic/*.xt)"
ls -la "$f"
python3 ../scenarios/measure.py "$scratch/p2-cc-tree.txt" "$bin" parse --format=tree "$f"
rm -f "$E2E_DIR"/traces/classic/*.xt

echo "== (4) parser time/RSS: app-heavy CLI trace (app:catalog:sum $lines_cli)"
(cd "$E2E_DIR" && docker compose exec -T -e XDEBUG_MODE=trace -e XDEBUG_TRIGGER=1 classic php bin/console app:catalog:sum "$lines_cli" >/dev/null 2>&1)
f="$(ls "$E2E_DIR"/traces/classic/*.xt)"
ls -la "$f"
python3 ../scenarios/measure.py "$scratch/p2-big-tree.txt" "$bin" parse --format=tree "$f"
rm -f "$E2E_DIR"/traces/classic/*.xt
