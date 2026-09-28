#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-yes.ini}"
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"

fresh_service classic || exit 1
port="$(port_of classic)"

(
    end=$((SECONDS + 25))
    while [ "$SECONDS" -lt "$end" ]; do
        curl -s -o /dev/null "http://127.0.0.1:$port/ping?background=1"
        sleep 0.05
    done
) &
bg=$!

cd "$E2E_DIR/app" || exit 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/classic --max-chars 20000 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$port/cart/7/items/2\",\"method\":\"DELETE\"}" \
    | python3 -c '
import json, sys
text = sys.stdin.read()
head, _, rest = text.partition("\n")
print(head)
body = rest.split("\n=== legacy-map stderr")[0]
try:
    r = json.loads(body)
    t = r["trace"]
    names = []
    def walk(n):
        names.append(n.get("function", ""))
        for c in n.get("children") or []:
            walk(c)
    walk(t["call_tree"])
    print("requested run_id:", r.get("run_id"), "| returned trace run_id:", t.get("run_id"), "| match:", r.get("run_id") == t.get("run_id"))
    print("returned uri:", t.get("uri"), "method:", t.get("http_method"))
    print("contains CartController->deleteItem:", any(n.endswith("CartController->deleteItem") for n in names))
    print("contains CartController->ping:", any(n.endswith("CartController->ping") for n in names))
except Exception as e:
    print("unparsable result:", body[:400], e)
'
wait "$bg"
sleep 3
echo "[after serve exited and background traffic ended] raw .xt left (not ingested, serve stopped): $(find "$E2E_DIR/traces/classic" -maxdepth 1 -name '*.xt' | wc -l); masked artifacts: $(find "$E2E_DIR/traces/classic/.legacy-map/artifacts" -name '*.json' 2>/dev/null | wc -l)"
