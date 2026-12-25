#!/usr/bin/env bash
set -u
# Runs every scenario, then checks what they printed.

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$here/../.." && pwd)"
logs="$here/../out/logs"
rm -rf "$logs" && mkdir -p "$logs"
failed=()

scenario() {
    local name="$1"
    shift
    echo "::group::$name"
    timeout 900 "$here/$1" "${@:2}" 2>&1 | tee "$logs/$name.txt"
    local rc="${PIPESTATUS[0]}"
    echo "::endgroup::"
    [ "$rc" = 0 ] || failed+=("$name: exit code $rc")
}

scenario p1 p1-cli-and-phpunit.sh
scenario p2-http-classic p2-http-correlation.sh classic
scenario p2-http-worker p2-http-correlation.sh worker
scenario p2-worker-mcp p2-worker-mcp.sh
scenario p2-concurrent p2-concurrent-correlation.sh
scenario p2-rebuild p2-rebuild-warmup.sh
scenario p2-large p2-large-trace.sh
scenario p3-default p3-init.sh default
scenario p3-scan-dir p3-init.sh scan-dir
scenario p4 p4-debug-vs-trace.sh
scenario p5 p5-reload-order.sh "$repo_root/testdata/vendor-sandwich.xt"
scenario p6 p6-multi-stack.sh
scenario p7 p7-filter-false-negatives.sh
scenario p8 p8-sensitive-data.sh
scenario p9 p9-doctor.sh

if [ "${#failed[@]}" -gt 0 ]; then
    printf 'FAILED %s\n' "${failed[@]}"
    exit 1
fi
"$here/check.sh" "$logs" || exit 1
echo "all scenarios passed"
