#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-ts2369-collect-return.ini}"
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
rfid='RFID-04A1B2C3D4E5F6'
token='sk_live_51HcE2eFixtureToken'
app_secret='e2e-fixture-not-a-secret'
secrets=("$rfid" "04A1B2C3D4E5F6" "sk_live_" "$app_secret")

fresh_service classic || exit 1
traced_request classic POST /api/badges/scan \
    -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
    --data "{\"rfid\":\"$rfid\"}"
sleep 1
trace="$(ls "$E2E_DIR"/traces/classic/*badges*.xt)"
out="$E2E_DIR/out/p8"
rm -rf "$out" && mkdir -p "$out"

echo "[raw trace before ingestion] $(basename "$trace")"
for s in "${secrets[@]}"; do
    printf '  %-28s occurrences in raw .xt: %s\n' "$s" "$(grep -o -F "$s" "$trace" | wc -l)"
done

cd "$E2E_DIR/app" || exit 1
"$bin" parse "$trace" > "$out/parse-default.json" 2>/dev/null
"$bin" parse --returns=type "$trace" > "$out/parse-returns-type.json" 2>/dev/null
"$bin" parse --format=markdown "$trace" > "$out/parse.md" 2>/dev/null
"$bin" parse --format=tree "$trace" > "$out/parse-tree.txt" 2>/dev/null
"$bin" parse --focus='App\Security\BadgeReader::identify' --reveal "$trace" > "$out/parse-focus-reveal.json" 2>/dev/null

python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/classic --max-chars 100000000 --wait-before 3 \
    --step get_last_trace '{"n":1}' --step list_traces '{}' > "$out/mcp.txt" 2>&1

echo "[outputs]"
for f in "$out"/*; do
    line="  $(basename "$f"):"
    for s in "${secrets[@]}"; do
        line+=" $s=$(grep -o -F "$s" "$f" | wc -l)"
    done
    echo "$line"
done

python3 - "$out/parse-default.json" "$out/parse-focus-reveal.json" <<'EOF'
import json, sys
def walk(n, out):
    out.append(n)
    for c in n.get("children") or []:
        walk(c, out)
    return out
for path, label in ((sys.argv[1], "default"), (sys.argv[2], "focus+reveal")):
    r = json.load(open(path))
    for n in walk(r["call_tree"], []):
        if n.get("function", "").startswith("App\\Security\\BadgeReader->"):
            print(f"  [{label}] {n['function']} params={n.get('params')} return={n.get('return')!r}")
EOF

echo "[disk after ingestion by serve]"
echo "  raw .xt files left in traces/classic: $(find "$E2E_DIR/traces/classic" -maxdepth 1 -name '*.xt' | wc -l)"
echo "  masked artifacts: $(find "$E2E_DIR/traces/classic/.legacy-map/artifacts" -name '*.json' 2>/dev/null | wc -l)"
for s in "${secrets[@]}"; do
    printf '  %-28s files under traces/classic containing it: %s\n' "$s" "$(grep -r -l -F "$s" "$E2E_DIR/traces/classic" 2>/dev/null | wc -l)"
done
