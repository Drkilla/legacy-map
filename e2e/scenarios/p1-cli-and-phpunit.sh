#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-2809-approx.ini}"
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
scratch="$E2E_DIR/out/p1"
rm -rf "$scratch" && mkdir -p "$scratch"
traces="$E2E_DIR/traces/classic"

fresh_service classic || exit 1
echo "[ini] $(tr '\n' ' ' < "$E2E_DIR/docker/ini/$XDEBUG_INI")"

echo "== (1) mandate command as is (no -d flags): what XDebug writes with this ini"
(cd "$E2E_DIR" && docker compose exec -T -e XDEBUG_MODE=trace -e XDEBUG_TRIGGER=1 classic php bin/console app:cart:recalculate 7 >/dev/null 2>&1)
echo "  files in mounted dir: $(find "$traces" -maxdepth 1 -name '*.xt' | wc -l); in container /tmp: $(cd "$E2E_DIR" && docker compose exec -T classic sh -c 'ls /tmp/*.xt 2>/dev/null' | tr '\n' ' ')"
(cd "$E2E_DIR" && docker compose exec -T classic sh -c 'cat /tmp/*.xt') > "$scratch/format0.xt"
"$bin" parse "$scratch/format0.xt" >/dev/null 2>"$scratch/format0.err"
echo "  legacy-map parse: $(head -1 "$scratch/format0.err")"

echo "== (2) legacy-map run, same ini, 3 successive runs of a console command"
cd "$E2E_DIR/app" || exit 1
for i in 1 2 3; do
    "$bin" run --compose-service classic --trace-dir "$traces" --format=tree -- php bin/console app:cart:recalculate "$i" >"$scratch/run-$i.tree" 2>"$scratch/run-$i.err"
    rc=$?
    echo "  run $i: rc=$rc $(grep -o 'run lm-[0-9a-f]*' "$scratch/run-$i.err" | head -1) tree_lines=$(wc -l < "$scratch/run-$i.tree") top=$(sed -n 3p "$scratch/run-$i.tree")"
done
echo "  raw .xt left: $(find "$traces" -maxdepth 1 -name '*.xt' | wc -l); masked artifacts: $(find "$traces/.legacy-map/artifacts" -name '*.json' | wc -l)"

echo "== (3) legacy-map run on the PHPUnit kernel-browser test"
"$bin" run --compose-service classic --trace-dir "$traces" --format=tree -- php vendor/bin/phpunit >"$scratch/phpunit.tree" 2>"$scratch/phpunit.err"
echo "  rc=$? $(grep -E 'OK \(|FAILURES|Tests:' "$scratch/phpunit.err" | head -1)"
echo "  tree lines: $(wc -l < "$scratch/phpunit.tree"); lines mentioning PHPUnit\\: $(grep -c 'PHPUnit\\' "$scratch/phpunit.tree")"
grep -n -E "Test->test|CartController->" "$scratch/phpunit.tree" | head -5
grep -h "⚠" "$scratch/phpunit.err" | head -3

echo "== (4) MCP trace_command (serve --compose-service classic)"
python3 ../scenarios/mcp_client.py --bin "$bin" --dir "$traces" --serve-arg=--compose-service=classic --max-chars 100000000 --wait-before 2 \
    --step trace_command '{"php_args":["vendor/bin/phpunit","--filter","DeleteOrderItemFromCartTest"]}' > "$scratch/mcp.txt" 2>&1
python3 - "$scratch/mcp.txt" <<'EOF'
import json, sys
text = open(sys.argv[1]).read()
head, _, rest = text.partition("\n")
body = rest.split("\n=== legacy-map stderr")[0]
print("  " + head)
r = json.loads(body)
t = r["trace"]
def walk(n, out):
    out.append(n)
    for c in n.get("children") or []:
        walk(c, out)
    return out
nodes = walk(t["call_tree"], [])
print("  run_id:", r["run_id"], "| trace run_id:", t.get("run_id"), "| exit_code:", r["exit_code"])
print("  payload chars:", len(body), "| nodes:", len(nodes), "| PHPUnit\\ nodes:", sum(1 for n in nodes if n.get("function", "").startswith("PHPUnit\\")))
print("  first app node under {main}:", next((c["function"] for c in t["call_tree"].get("children", []) if c.get("function", "").startswith("App\\")), None))
print("  output tail:", r["output_tail"].splitlines()[-1] if r["output_tail"] else "")
EOF
