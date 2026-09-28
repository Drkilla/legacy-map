#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
image="legacy-map-e2e-php:${XDEBUG_FROM}"
scratch="$E2E_DIR/out"
mkdir -p "$scratch"
dir="$E2E_DIR/traces/p1"

echo "== (1) mandate command against an Octopus 28/09-like ini (debug only, start_with_request=yes)"
rm -rf "$dir" && mkdir -p "$dir"
docker rm -f lm-p1 >/dev/null 2>&1
docker run -d --name lm-p1 -e SERVER_NAME=:80 -v "$E2E_DIR/app:/app" \
    -v "$E2E_DIR/docker/ini/octopus-2809-approx.ini:/usr/local/etc/php/conf.d/99-xdebug-e2e.ini:ro" \
    -v "$dir:/tmp/xdebug-traces" "$image" >/dev/null
sleep 3
docker exec -e XDEBUG_MODE=trace -e XDEBUG_TRIGGER=1 lm-p1 php bin/console app:cart:recalculate 7 2>/dev/null
echo "rc=$?  files in mounted dir: $(ls "$dir" | wc -l)  files in container /tmp: $(docker exec lm-p1 sh -c 'ls /tmp/*.xt')"
docker exec lm-p1 sh -c 'sed -n 4p /tmp/*.xt'
docker cp "lm-p1:$(docker exec lm-p1 sh -c 'ls /tmp/*.xt' | head -1)" "$scratch/p1-format0.xt" >/dev/null
"$bin" parse "$scratch/p1-format0.xt" >/dev/null 2>"$scratch/p1-format0.err"
echo "legacy-map parse rc=$? : $(head -1 "$scratch/p1-format0.err")"

echo "== (2) same command + XDEBUG_CONFIG output_dir + php -d trace_format=1, run 3 times under 'legacy-map watch'"
(cd "$E2E_DIR/app" && timeout 25 "$bin" watch "$dir" >"$scratch/p1-watch.log" 2>&1 &)
sleep 1
for run in 1 2 3; do
    docker exec -e XDEBUG_MODE=trace -e XDEBUG_TRIGGER=1 -e XDEBUG_CONFIG="output_dir=/tmp/xdebug-traces" lm-p1 \
        php -d xdebug.trace_format=1 bin/console app:cart:recalculate "$run" >/dev/null 2>&1
    echo "run $run rc=$? files: $(ls "$dir" | tr '\n' ' ')"
    sleep 3
done
sleep 12
echo "[legacy-map watch log]"
cat "$scratch/p1-watch.log"
docker rm -f lm-p1 >/dev/null

echo "== (3) PHPUnit kernel-browser test traced with the mandate command, exposed through MCP"
export XDEBUG_INI=octopus-ts2369.ini
fresh_service classic >/dev/null || exit 1
(cd "$E2E_DIR" && docker compose exec -T -e XDEBUG_MODE=trace -e XDEBUG_TRIGGER=1 classic php vendor/bin/phpunit 2>&1 | tail -1)
list_traces classic
cd "$E2E_DIR/app" || exit 1
"$bin" parse --format=tree "$E2E_DIR"/traces/classic/*.xt 2>/dev/null > "$scratch/p1-phpunit-tree.txt"
echo "tree lines: $(wc -l < "$scratch/p1-phpunit-tree.txt"); lines mentioning PHPUnit\\: $(grep -c 'PHPUnit\\' "$scratch/p1-phpunit-tree.txt")"
grep -n -E "Test->test|CartController->" "$scratch/p1-phpunit-tree.txt" | head -5
python3 ../scenarios/mcp_client.py --bin "$bin" --dir ../traces/classic --max-chars 200 --wait-before 5 \
    --step list_traces '{}' --step get_last_trace '{"n":1}' --step get_trace_by_uri '{"uri":"/cart"}'
