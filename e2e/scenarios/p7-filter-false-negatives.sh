#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-ts2369-collect-return.ini}"
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
fresh_service classic || exit 1
traced_request classic DELETE /cart/7/items/2 >/dev/null
sleep 1
trace="$(ls "$E2E_DIR"/traces/classic/*cart*.xt)"
mkdir -p "$E2E_DIR/out"
cd "$E2E_DIR/app" || exit 1

echo "[raw trace] OrderPaymentProcessor->process entries: $(grep -c 'OrderPaymentProcessor->process' "$trace"), R lines: $(awk -F'\t' '$3=="R"' "$trace" | wc -l)"
for ns in 'App\' 'App\,Sylius\Component\Core\OrderProcessing\' 'App\,Sylius\'; do
    echo "[tree --app-ns=$ns] lines matching target/app processors:"
    "$bin" parse --format=tree --app-ns="$ns" "$trace" 2>/dev/null | grep -E "OrderPaymentProcessor|CompositeOrderProcessor|LoyaltyPointsProcessor" || echo "  (none)"
done

"$bin" parse --no-collapse "$trace" 2>/dev/null > "$E2E_DIR/out/p7-nocollapse.json"
python3 - "$trace" "$E2E_DIR/out/p7-nocollapse.json" <<'EOF'
import json, sys
raw_path, tree_path = sys.argv[1:3]
raw = set()
for line in open(raw_path, errors="replace"):
    p = line.rstrip("\n").split("\t")
    if len(p) > 6 and p[2] == "0" and p[5].startswith("App\\"):
        raw.add(p[5])
seen = set()
def walk(n):
    seen.add(n.get("function", ""))
    for c in n.get("children") or []:
        walk(c)
walk(json.load(open(tree_path))["call_tree"])
missing = sorted(raw - seen)
print(f"[false negatives] distinct App\\ functions in raw trace: {len(raw)}; in tree (--no-collapse): {len(raw & seen)}; missing: {len(missing)} ({100*len(missing)/len(raw):.1f}%)")
for m in missing:
    print("  missing:", m)
EOF

for mode in truncate type; do
    printf '[returns=%s] App\\Entity\\Order->getTotal return values: ' "$mode"
    "$bin" parse --returns="$mode" "$trace" 2>/dev/null | python3 -c '
import json, sys
vals = []
def walk(n):
    if n.get("function", "").endswith("Order->getTotal"):
        vals.append(n.get("return"))
    for c in n.get("children") or []:
        walk(c)
walk(json.load(sys.stdin)["call_tree"])
print(vals)'
done

focus='Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor::process'
echo "[focus=$focus] tree:"
"$bin" parse --format=tree --focus="$focus" "$trace" 2>/dev/null | sed -n '/OrderPaymentProcessor->process/,/setPaymentState/p'
"$bin" parse --focus="$focus" "$trace" 2>/dev/null | python3 -c '
import json, sys
r = json.load(sys.stdin)
def walk(n, out):
    out.append(n)
    for c in n.get("children") or []:
        walk(c, out)
    return out
nodes = walk(r["call_tree"], [])
target = next(n for n in nodes if n.get("focus"))
print("[focus] returns inside", target["function"] + ":")
for c in walk(target, [])[1:]:
    if c.get("return") is not None:
        print("   ", c["function"], "->", c["return"])
print("[filter_report]", json.dumps(r.get("filter_report")))
print("[warnings]", r.get("warnings"))'
