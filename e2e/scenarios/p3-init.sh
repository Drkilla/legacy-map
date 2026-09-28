#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-2809-approx.ini}"
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
export LEGACY_MAP_HOME
LEGACY_MAP_HOME="$(mktemp -d)"
repo_root="$(git -C "$E2E_DIR" rev-parse --show-toplevel)"

proof() {
    printf 'status=%s diff=%s' \
        "$(git -C "$1" status --porcelain=v1 -uall | sha256sum | cut -c1-16)" \
        "$(git -C "$1" diff --binary HEAD | sha256sum | cut -c1-16)"
}

echo "== (1) legacy-map init in a clean git project"
tmp_repo="$(mktemp -d)"
(cd "$tmp_repo" && git init -q && printf 'services:\n  php:\n    image: dunglas/frankenphp\n' > compose.yaml && printf '/vendor/\n' > .gitignore \
    && git add . && git -c user.email=e2e@example.invalid -c user.name=e2e commit -qm init)
echo "  before: $(proof "$tmp_repo") porcelain='$(git -C "$tmp_repo" status --porcelain)'"
(cd "$tmp_repo" && "$bin" init --skip-check >/dev/null 2>&1)
echo "  init rc=$?"
echo "  after:  $(proof "$tmp_repo") porcelain='$(git -C "$tmp_repo" status --porcelain)'"
rm -rf "$tmp_repo"

echo "== (2) legacy-map setup / teardown on the fixture (project = the legacy-map repository)"
fresh_service classic >/dev/null || exit 1
port="$(port_of classic)"
before="$(proof "$repo_root")"
echo "  before setup:    $before"
echo "  container before: $(cd "$E2E_DIR" && docker compose exec -T classic php -r 'echo "mode=", getenv("XDEBUG_MODE") ?: ini_get("xdebug.mode"), " start=", ini_get("xdebug.start_with_request"), " output_dir=", ini_get("xdebug.output_dir"), " format=", ini_get("xdebug.trace_format");')"

(cd "$E2E_DIR" && "$bin" setup --service classic 2>&1 | sed 's/^/  | /')
state_dir="$(find "$LEGACY_MAP_HOME/projects" -maxdepth 1 -mindepth 1 -type d -name 'e2e-*' | head -1)"
traces="$state_dir/traces"
echo "  after setup:     $(proof "$repo_root")"
override="$state_dir/compose.override.yaml"
echo "  container during: $(cd "$E2E_DIR" && docker compose -f compose.yaml -f "$override" exec -T classic php -r 'echo "mode=", getenv("XDEBUG_MODE") ?: ini_get("xdebug.mode"), " start=", ini_get("xdebug.start_with_request"), " output_dir=", ini_get("xdebug.output_dir"), " format=", ini_get("xdebug.trace_format"), " XDEBUG_SESSION=", getenv("XDEBUG_SESSION") ?: "unset";')"
for _ in $(seq 1 60); do curl -s -o /dev/null -m 2 "http://127.0.0.1:$port/ping" && break; sleep 1; done
curl -s -o /dev/null "http://127.0.0.1:$port/ping"
curl -s -o /dev/null "http://127.0.0.1:$port/cart/7/items/2?XDEBUG_TRACE=1" -X DELETE
sleep 1
echo "  traces after 1 untriggered + 1 triggered request: $(ls "$traces" | tr '\n' ' ')"

cd "$E2E_DIR/app" || exit 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir "$traces" --max-chars 300 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$port/cart/7/items/2\",\"method\":\"DELETE\"}" 2>&1 | sed -n '1,2p' | sed 's/^/  /'

(cd "$E2E_DIR" && "$bin" teardown 2>&1 | sed 's/^/  | /')
after="$(proof "$repo_root")"
echo "  after teardown:  $after"
[ "$before" = "$after" ] && echo "  PROOF: identical" || echo "  PROOF: DIFFERENT"
echo "  container after: $(cd "$E2E_DIR" && docker compose exec -T classic php -r 'echo "mode=", getenv("XDEBUG_MODE") ?: ini_get("xdebug.mode"), " start=", ini_get("xdebug.start_with_request"), " output_dir=", ini_get("xdebug.output_dir"), " format=", ini_get("xdebug.trace_format");')"
echo "  state dir left: $(ls "$state_dir" | tr '\n' ' ')"
rm -rf "$LEGACY_MAP_HOME"
