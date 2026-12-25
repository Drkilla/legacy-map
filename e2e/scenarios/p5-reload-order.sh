#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
src="${1:?usage: p5-reload-order.sh <a small real trace file>}"
dir="$(mktemp -d)"

ts=1790500000
for uri in _zz_old_report _admin_constants_list-update _api_orders _cart_7_items_2 _checkout; do
    for i in 1 2 3 4 5; do
        ts=$((ts + 60))
        cp "$src" "$dir/trace.2947952957.${uri}.${ts}.00000${i}.xt"
    done
done
cp "$src" "$dir/trace.2947952957._checkout.1790599999.999999.xt"
touch -d '2 days ago' "$dir"/trace.2947952957._zz_old_report.*

echo "[files on disk: $(ls "$dir" | wc -l); newest by timestamp in name: trace.2947952957._checkout.1790599999.999999.xt; oldest (mtime 2 days ago): _zz_old_report]"

cd "$E2E_DIR/app" || exit 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir "$dir" --max-chars 100000 \
    --step list_traces '{}' --step get_last_trace '{"n":1}' \
    | python3 -c '
import json, sys
text = sys.stdin.read()
blocks = text.split("=== ")
for b in blocks[1:]:
    head, _, body = b.partition("\n")
    if head.startswith("list_traces"):
        items = json.loads(body)
        print("list_traces returned", len(items), "entries; first 3 (newest-first order):")
        for it in items[:3]:
            print("  ", it.get("uri"), "|", it.get("status"), "|", it["trace_file"].rsplit("/", 1)[-1])
        counts = {}
        for it in items:
            counts[it.get("uri")] = counts.get(it.get("uri"), 0) + 1
        print("  entries per uri (on disk: 5 each, 6 for /checkout, /zz/old/report has the oldest mtime):", counts)
    elif head.startswith("get_last_trace"):
        items = json.loads(body)
        print("get_last_trace(1) ->", items[0].get("uri"), "| file:", items[0]["trace_file"].rsplit("/", 1)[-1])
'
echo "[after serve] raw .xt left: $(find "$dir" -maxdepth 1 -name '*.xt' | wc -l); masked artifacts: $(find "$dir/.legacy-map/artifacts" -name '*.json' 2>/dev/null | wc -l)"
rm -rf "$dir"
