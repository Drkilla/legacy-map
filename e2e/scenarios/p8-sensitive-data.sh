#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-ts2369-collect-return.ini}"
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
rfid='RFID-04A1B2C3D4E5F6'
token='sk_live_51HcE2eFixtureToken'
app_secret='e2e-fixture-not-a-secret'

fresh_service classic || exit 1
traced_request classic POST /api/badges/scan \
    -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
    --data "{\"rfid\":\"$rfid\"}"
sleep 1
trace="$(ls "$E2E_DIR"/traces/classic/*badges*.xt)"
out="$E2E_DIR/out"
mkdir -p "$out"

cd "$E2E_DIR/app" || exit 1
"$bin" parse "$trace" > "$out/p8-parse-default.json" 2>/dev/null
"$bin" parse --returns=type "$trace" > "$out/p8-parse-returns-type.json" 2>/dev/null
"$bin" parse --format=markdown "$trace" > "$out/p8-parse.md" 2>/dev/null

for secret in "$rfid" "$token" "$app_secret"; do
    printf '%-32s raw .xt: %4s | parse json: %3s | parse --returns=type: %3s | markdown: %3s\n' "$secret" \
        "$(grep -o -F "$secret" "$trace" | wc -l)" \
        "$(grep -o -F "$secret" "$out/p8-parse-default.json" | wc -l)" \
        "$(grep -o -F "$secret" "$out/p8-parse-returns-type.json" | wc -l)" \
        "$(grep -o -F "$secret" "$out/p8-parse.md" | wc -l)"
done

python3 - "$out/p8-parse-default.json" "$rfid" "$token" <<'EOF'
import json, sys
path, rfid, token = sys.argv[1:4]
tree = json.load(open(path))["call_tree"]
def walk(n):
    blob = json.dumps({k: n.get(k) for k in ("params", "return")})
    if rfid in blob or token in blob:
        print("  node:", n["function"], "| params:", n.get("params"), "| return:", n.get("return"))
    for c in n.get("children") or []:
        walk(c)
walk(tree)
EOF
