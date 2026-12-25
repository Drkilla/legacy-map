#!/usr/bin/env bash
# Checks the scenario output written by run-all.sh: check.sh <log directory>
set -u

logs="${1:?usage: check.sh <log directory>}"
bad=0

count() {
    local name="$1" want="$2" pattern="$3" got
    got="$(grep -c -E -- "$pattern" "$logs/$name.txt" 2>/dev/null)"
    if [ "${got:-0}" != "$want" ]; then
        echo "FAILED $name: ${got:-0} line(s) instead of $want for: $pattern"
        bad=1
    fi
}

count p1 3 '^  run [1-3]: rc=0 run lm-'
count p1 1 '^  rc=0 OK \(1 test'
count p1 1 '\| exit_code: 0$'

count p2-http-classic 1 'CartController->deleteItem: True \| CartController->ping: False'
count p2-http-classic 1 'raw \.xt left: 0; masked artifacts: 4'
count p2-http-worker 1 'no trace for run lm-'
count p2-worker-mcp 1 'no trace for run lm-'
count p2-concurrent 1 'match: True$'
count p2-concurrent 1 'contains CartController->deleteItem: True'
count p2-concurrent 1 'contains CartController->ping: False'
count p2-rebuild 2 "container_rebuild: \{'compilations': 1"
count p2-rebuild 2 'container_rebuild: None'
count p2-large 1 '^after serve: raw \.xt left: 0; masked artifacts: 1 '
count p2-large 2 '^\[measure\] rc=0 '

for variant in p3-default p3-scan-dir; do
    count "$variant" 1 '^  init rc=0$'
    count "$variant" 1 '^  setup rc=0$'
    count "$variant" 1 '^  teardown rc=0$'
    count "$variant" 1 '^  setup rc=1$'
    count "$variant" 2 'PROOF: identical$'
    count "$variant" 0 'PROOF: DIFFERENT'
    count "$variant" 1 'files under LEGACY_MAP_HOME: 0$'
    count "$variant" 1 'container recreated: no$'
done

count p4 1 '^classic, trigger, mode=debug,trace .*trace_files=1 '
count p4 1 '^classic, trigger, only XDEBUG_TRACE .*trace_files=1 '
count p4 1 '^classic, trigger, only XDEBUG_SESSION cookie .*trace_files=0 '
count p4 1 '^classic, yes \(debug always on\), no trigger .*trace_files=1 '
count p4 1 '^classic, trigger \+ env XDEBUG_SESSION, no trigger .*trace_files=0 '
count p4 1 '^classic, trigger \+ env XDEBUG_SESSION, XDEBUG_TRACE .*trace_files=1 '
count p4 2 '^worker, trigger, .*trace_files=0 '

count p5 1 '^get_last_trace\(1\) -> /checkout '
count p5 1 'raw \.xt left: 0; masked artifacts: 26'
count p6 1 'no trace for run lm-'
count p7 1 'missing: 0 \(0\.0%\)$'
count p7 1 "\[returns=truncate\].*\['15660', '15660', '15660'\]"
count p7 1 "\[returns=type\].*\['int', 'int', 'int'\]"

count p8 4 'occurrences in raw \.xt: [1-9]'
count p8 8 'RFID-04A1B2C3D4E5F6=0 04A1B2C3D4E5F6=0 sk_live_=0 e2e-fixture-not-a-secret=0$'
count p8 8 'containing it: 0$'
count p8 1 'raw \.xt files left in traces/classic: 0$'

count p9 3 '^  rc=1$'
count p9 1 '^  rc=0$'
count p9 1 'renamed settings: XDebug 2 settings ignored'
count p9 1 'XDEBUG_MODE environment variable \("off"\)'

exit "$bad"
