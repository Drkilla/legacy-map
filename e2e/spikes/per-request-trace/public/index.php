<?php

function spike_work(string $uri): int
{
    return strlen($uri) * 2;
}

$handler = static function (): void {
    $run = $_SERVER['HTTP_X_LEGACY_MAP_RUN'] ?? null;
    $file = null;
    if (null !== $run) {
        if (false !== xdebug_get_tracefile_name()) {
            xdebug_stop_trace();
        }
        $file = xdebug_start_trace('/tmp/xdebug-traces/run-'.preg_replace('/[^A-Za-z0-9_-]/', '', $run), XDEBUG_TRACE_COMPUTERIZED);
    }

    $result = spike_work($_SERVER['REQUEST_URI']);

    if (null !== $run) {
        xdebug_stop_trace();
    }

    header('Content-Type: application/json');
    echo json_encode(['uri' => $_SERVER['REQUEST_URI'], 'result' => $result, 'trace' => $file, 'pid' => getmypid()]);
};

while (frankenphp_handle_request($handler)) {
    gc_collect_cycles();
}
