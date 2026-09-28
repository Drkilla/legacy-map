#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

svc="${1:-worker}"

fresh_service "$svc" || exit 1

echo "[req 1] GET /ping (triggered like legacy-map trigger_trace)"
traced_request "$svc" GET /ping
echo "[req 2] DELETE /cart/7/items/2 (triggered)"
traced_request "$svc" DELETE /cart/7/items/2
echo "[req 3] GET /ping (triggered)"
traced_request "$svc" GET /ping
sleep 2

list_traces "$svc"

for f in "$E2E_DIR"/traces/"$svc"/*.xt; do
    [ -e "$f" ] || continue
    echo "[content $(basename "$f")]"
    printf '  TRACE START lines: %s\n' "$(grep -c '^TRACE START' "$f")"
    printf '  TRACE END lines:   %s\n' "$(grep -c '^TRACE END' "$f")"
    printf '  HttpKernel->handle entries: %s\n' "$(awk -F'\t' '$3=="0" && $6 ~ /HttpKernel->handle$/' "$f" | wc -l)"
    printf '  CartController->ping entries: %s\n' "$(awk -F'\t' '$3=="0" && $6 ~ /CartController->ping$/' "$f" | wc -l)"
    printf '  CartController->deleteItem entries: %s\n' "$(awk -F'\t' '$3=="0" && $6 ~ /CartController->deleteItem$/' "$f" | wc -l)"
done

echo "[xdebug log: trigger decisions]"
grep -h -E "Checking if trigger|Trigger value|Activating|not activating|Could not connect|Connecting to" "$E2E_DIR"/traces/"$svc"-log/xdebug.log 2>/dev/null | sed -E 's/^\[[0-9]+\] //' | sort | uniq -c
