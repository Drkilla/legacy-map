#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

svc="${1:-worker}"

fresh_service "$svc" || exit 1

echo "[req 1] GET /ping (triggered like legacy-map trigger_trace)"
traced_request "$svc" GET /ping
echo "[req 2] DELETE /cart/7/items/2 (triggered)"
traced_request "$svc" DELETE /cart/7/items/2
echo "[req 3] GET /ping (triggered)"
traced_request "$svc" GET /ping
sleep 2

list_traces "$svc"

for f in "$E2E_DIR"/traces/"$svc"/*.xt; do
    [ -e "$f" ] || continue
    echo "[content $(basename "$f")]"
    printf '  TRACE START lines: %s\n' "$(grep -c '^TRACE START' "$f")"
    printf '  TRACE END lines:   %s\n' "$(grep -c '^TRACE END' "$f")"
    printf '  HttpKernel->handle entries: %s\n' "$(awk -F'\t' '$3=="0" && $6 ~ /HttpKernel->handle$/' "$f" | wc -l)"
    printf '  CartController->ping entries: %s\n' "$(awk -F'\t' '$3=="0" && $6 ~ /CartController->ping$/' "$f" | wc -l)"
    printf '  CartController->deleteItem entries: %s\n' "$(awk -F'\t' '$3=="0" && $6 ~ /CartController->deleteItem$/' "$f" | wc -l)"
done

echo "[xdebug log: trigger decisions]"
grep -h -E "Checking if trigger|Trigger value|Activating|not activating|Could not connect|Connecting to" "$E2E_DIR"/traces/"$svc"-log/xdebug.log 2>/dev/null | sed -E 's/^\[[0-9]+\] //' | sort | uniq -c

[ -n "${LEGACY_MAP_BIN:-}" ] || exit 0
echo "[legacy-map trigger_trace on $svc, with the 3 traces above already in the directory]"
cd "$E2E_DIR/app" || exit 1
python3 ../scenarios/mcp_client.py --bin "$LEGACY_MAP_BIN" --dir "../traces/$svc" --max-chars 100000000 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$(port_of "$svc")/cart/7/items/2\",\"method\":\"DELETE\"}" \
    --step list_traces '{}' \
    | python3 -c '
import json, sys
text = sys.stdin.read()
for block in text.split("=== ")[1:]:
    head, _, body = block.partition("\n")
    body = body.split("\n=== legacy-map stderr")[0]
    print("  " + head)
    try:
        r = json.loads(body)
    except Exception:
        print("    " + body[:300].replace("\n", " "))
        continue
    if "trace" in r:
        t = r["trace"]
        names = []
        def walk(n):
            names.append(n.get("function", ""))
            for c in n.get("children") or []:
                walk(c)
        walk(t["call_tree"])
        print("    requested run_id:", r.get("run_id"), "| trace run_id:", t.get("run_id"), "| uri:", t.get("uri"), t.get("http_method"))
        print("    CartController->deleteItem:", any(n.endswith("CartController->deleteItem") for n in names), "| CartController->ping:", any(n.endswith("CartController->ping") for n in names))
    else:
        for e in (r if isinstance(r, list) else r.get("traces") or []):
            print("    list:", e.get("status"), e.get("uri"), e.get("run_id"))
'
echo "  raw .xt left: $(find "$E2E_DIR/traces/$svc" -maxdepth 1 -name '*.xt' | wc -l); masked artifacts: $(find "$E2E_DIR/traces/$svc/.legacy-map/artifacts" -name '*.json' 2>/dev/null | wc -l)"
