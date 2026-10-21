#!/usr/bin/env bash
export XDEBUG_INI="${XDEBUG_INI:-octopus-2809-approx.ini}"
variant="${1:-default}"
case "$variant" in
    default) ;;
    octopus) export COMPOSE_FILE="compose.yaml:docker/compose.octopus.yaml" ;;
    *) echo "usage: $0 [default|octopus]" >&2; exit 2 ;;
esac
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
export LEGACY_MAP_HOME
LEGACY_MAP_HOME="$(mktemp -d)"
repo_root="$(git -C "$E2E_DIR" rev-parse --show-toplevel)"
echo "== variant $variant (COMPOSE_FILE=${COMPOSE_FILE:-unset}, XDEBUG_INI=$XDEBUG_INI)"

proof() {
    printf 'status=%s diff=%s' \
        "$(git -C "$1" status --porcelain=v1 -uall | sha256sum | cut -c1-16)" \
        "$(git -C "$1" diff --binary HEAD | sha256sum | cut -c1-16)"
}

container_facts() {
    (cd "$E2E_DIR" && docker compose exec -T classic php -r '
        $env = fn ($k) => getenv($k) === false ? "unset" : "\"" . getenv($k) . "\"";
        $loaded = array_values(array_filter(array_map("trim", explode(",", (string) php_ini_scanned_files())), fn ($f) => str_contains($f, "legacy-map")));
        echo "XDEBUG_MODE=", $env("XDEBUG_MODE"), " PHP_INI_SCAN_DIR=", $env("PHP_INI_SCAN_DIR"),
            " active_mode=", implode(",", xdebug_info("mode")) ?: "off",
            " start=", ini_get("xdebug.start_with_request"), " output_dir=", ini_get("xdebug.output_dir"),
            " format=", ini_get("xdebug.trace_format"), " XDEBUG_SESSION=", $env("XDEBUG_SESSION"),
            " legacy_map_ini=", $loaded ? implode(",", $loaded) : "none";' 2>/dev/null)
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
[ "$variant" = octopus ] && rm -rf "$E2E_DIR/xdebug-traces"
fresh_service classic >/dev/null || exit 1
port="$(port_of classic)"
before="$(proof "$repo_root")"
echo "  before setup:    $before"
echo "  container before: $(container_facts)"

(cd "$E2E_DIR" && "$bin" setup --service classic 2>&1 | sed 's/^/  | /'; echo "  setup rc=${PIPESTATUS[0]}")
state_dir="$(find "$LEGACY_MAP_HOME/projects" -maxdepth 1 -mindepth 1 -type d -name 'e2e-*' | head -1)"
traces="$state_dir/traces"
echo "  after setup:     $(proof "$repo_root")"
echo "  state dir after setup: $(ls "$state_dir" 2>/dev/null | tr '\n' ' ')"
echo "  container during: $(container_facts)"
for _ in $(seq 1 60); do curl -s -o /dev/null -m 2 "http://127.0.0.1:$port/ping" && break; sleep 1; done
curl -s -o /dev/null "http://127.0.0.1:$port/ping"
curl -s -o /dev/null "http://127.0.0.1:$port/cart/7/items/2?XDEBUG_TRACE=1" -X DELETE
sleep 1
echo "  traces after 1 untriggered + 1 triggered request: $(ls "$traces" 2>/dev/null | tr '\n' ' ')"
[ "$variant" = octopus ] && echo "  project ./xdebug-traces after the requests: $(ls -A "$E2E_DIR/xdebug-traces" | tr '\n' ' ')"

cd "$E2E_DIR/app" || exit 1
python3 ../scenarios/mcp_client.py --bin "$bin" --dir "$traces" --max-chars 300 \
    --step trigger_trace "{\"url\":\"http://127.0.0.1:$port/cart/7/items/2\",\"method\":\"DELETE\"}" 2>&1 | sed -n '1,2p' | sed 's/^/  /'

(cd "$E2E_DIR" && "$bin" teardown 2>&1 | sed 's/^/  | /'; echo "  teardown rc=${PIPESTATUS[0]}")
after="$(proof "$repo_root")"
echo "  after teardown:  $after"
[ "$before" = "$after" ] && echo "  PROOF: identical" || echo "  PROOF: DIFFERENT"
echo "  container after: $(container_facts)"
echo "  state dir left: $(ls "$state_dir" 2>/dev/null | tr '\n' ' ')"
rm -rf "$LEGACY_MAP_HOME"

echo "== (3) overlay rejected by docker compose config (container trace dir with an empty section)"
LEGACY_MAP_HOME="$(mktemp -d)"
id_before="$(cd "$E2E_DIR" && docker compose ps -q classic)"
before="$(proof "$repo_root")"
(cd "$E2E_DIR" && "$bin" setup --service classic --container-trace-dir /tmp/xdebug::traces 2>&1 | sed -n '1,3p' | sed 's/^/  | /'; echo "  setup rc=${PIPESTATUS[0]}")
echo "  files under LEGACY_MAP_HOME: $(find "$LEGACY_MAP_HOME" -type f | wc -l)"
echo "  container recreated: $([ "$id_before" = "$(cd "$E2E_DIR" && docker compose ps -q classic)" ] && echo no || echo yes)"
[ "$before" = "$(proof "$repo_root")" ] && echo "  PROOF: identical" || echo "  PROOF: DIFFERENT"
echo "  container: $(container_facts)"
rm -rf "$LEGACY_MAP_HOME"
