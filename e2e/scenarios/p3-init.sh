#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

bin="${LEGACY_MAP_BIN:?set LEGACY_MAP_BIN}"
image="legacy-map-e2e-php:${XDEBUG_FROM}"
repo="$(mktemp -d)"

echo "== (1) legacy-map init in a clean git project"
cd "$repo" || exit 1
git init -q
printf 'services:\n  php:\n    image: dunglas/frankenphp\n' > compose.yaml
printf '/vendor/\n' > .gitignore
git add . && git -c user.email=e2e@example.invalid -c user.name=e2e commit -qm init
echo "[before] git status --porcelain: '$(git status --porcelain)'"
"$bin" init --skip-check >/dev/null 2>"$repo.stderr"
echo "init rc=$?"
echo "[after] git status --porcelain:"
git status --porcelain
grep -A3 "Option A\|Option B" "$repo.stderr"
cp xdebug-trace.ini "$E2E_DIR/docker/ini/legacy-map-init.ini"

echo "== (2) the generated ini inside the FrankenPHP container"
dir="$E2E_DIR/traces/p3"
rm -rf "$dir" && mkdir -p "$dir"
docker rm -f lm-p3 >/dev/null 2>&1
docker run -d --name lm-p3 -p 8085:80 -e SERVER_NAME=:80 -e APP_ENV=dev -v "$E2E_DIR/app:/app" \
    -v "$E2E_DIR/docker/ini/legacy-map-init.ini:/usr/local/etc/php/conf.d/99-xdebug-e2e.ini:ro" \
    -v "$dir:/tmp/xdebug-traces" "$image" >/dev/null
for _ in $(seq 1 60); do curl -s -o /dev/null -m 2 http://127.0.0.1:8085/.well-known/none && break; sleep 1; done
curl -sS "http://127.0.0.1:8085/ping?XDEBUG_TRACE=1"
echo
echo "files in mounted trace dir: $(ls "$dir" | wc -l)"
echo "files in container /tmp: $(docker exec lm-p3 sh -c 'ls /tmp/*.xt')"
docker logs lm-p3 2>&1 | grep -o "The setting 'xdebug.trace_output_dir' has been renamed" | head -1
docker rm -f lm-p3 >/dev/null
rm -rf "$repo" "$repo.stderr"
