package doctor

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	StatusOK   = "ok"
	StatusWarn = "warn"
	StatusFail = "fail"
)

type Facts struct {
	Loaded           bool     `json:"loaded"`
	Version          string   `json:"version"`
	ModeEnv          string   `json:"mode_env"`
	ModeINI          string   `json:"mode_ini"`
	Start            string   `json:"start"`
	OutputDir        string   `json:"output_dir"`
	Format           string   `json:"format"`
	Name             string   `json:"name"`
	CollectReturn    string   `json:"collect_return"`
	Compression      string   `json:"compression"`
	FrankenPHPConfig string   `json:"frankenphp_config"`
	AppEnv           string   `json:"app_env"`
	CacheContainer   string   `json:"cache_container"`
	CacheStale       bool     `json:"cache_stale"`
	Renamed          []string `json:"renamed,omitempty"`
	ProbeVisible     *bool    `json:"probe_visible,omitempty"`
	HostTraceDir     string   `json:"host_trace_dir,omitempty"`
}

type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

const FactsScript = `$env = getenv('APP_ENV') ?: 'dev';
$containers = glob('var/cache/' . $env . '/*Container*.php') ?: [];
$container = '';
foreach ($containers as $c) { if (!str_contains($c, 'preload')) { $container = $c; break; } }
$stale = false;
if ($container !== '') {
    $t = filemtime($container);
    $inputs = array_merge(glob('config/*') ?: [], glob('config/*/*') ?: [], ['src/Kernel.php', '.env', '.env.local']);
    foreach ($inputs as $f) { if (is_file($f) && filemtime($f) > $t) { $stale = true; break; } }
}
echo "\n", json_encode([
    'loaded' => extension_loaded('xdebug'),
    'version' => (string) phpversion('xdebug'),
    'mode_env' => (string) getenv('XDEBUG_MODE'),
    'mode_ini' => (string) ini_get('xdebug.mode'),
    'start' => (string) ini_get('xdebug.start_with_request'),
    'output_dir' => (string) ini_get('xdebug.output_dir'),
    'format' => (string) ini_get('xdebug.trace_format'),
    'name' => (string) ini_get('xdebug.trace_output_name'),
    'collect_return' => (string) ini_get('xdebug.collect_return'),
    'compression' => (string) ini_get('xdebug.use_compression'),
    'frankenphp_config' => (string) getenv('FRANKENPHP_CONFIG'),
    'app_env' => $env,
    'cache_container' => $container,
    'cache_stale' => $stale,
]), "\n";`

var renamedPattern = regexp.MustCompile(`The setting '([a-z_.]+)' has been renamed`)

func ParseFacts(output string) (Facts, error) {
	var f Facts
	lines := strings.Split(strings.TrimSpace(output), "\n")
	found := false
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			if err := json.NewDecoder(strings.NewReader(line)).Decode(&f); err != nil {
				return f, fmt.Errorf("unreadable facts: %w", err)
			}
			found = true
			break
		}
	}
	if !found {
		return f, errors.New("php did not print the facts (is php available?): " + firstLine(output))
	}
	seen := map[string]bool{}
	for _, m := range renamedPattern.FindAllStringSubmatch(output, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			f.Renamed = append(f.Renamed, m[1])
		}
	}
	return f, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func effectiveMode(f Facts) string {
	if f.ModeEnv != "" {
		return f.ModeEnv
	}
	return f.ModeINI
}

func hasMode(mode, want string) bool {
	for _, m := range strings.Split(mode, ",") {
		if strings.TrimSpace(m) == want {
			return true
		}
	}
	return false
}

func Evaluate(f Facts) []Check {
	var checks []Check
	add := func(name, status, detail, fix string) {
		checks = append(checks, Check{Name: name, Status: status, Detail: detail, Fix: fix})
	}

	if !f.Loaded {
		add("xdebug", StatusFail, "XDebug is not loaded", "install XDebug 3 in the PHP image (install-php-extensions xdebug) and restart the service")
		return checks
	}
	add("xdebug", StatusOK, "XDebug "+f.Version+" loaded", "")

	mode := effectiveMode(f)
	switch {
	case hasMode(mode, "trace"):
		add("mode", StatusOK, "xdebug.mode="+mode, "")
	case f.ModeEnv != "":
		add("mode", StatusFail, fmt.Sprintf("the XDEBUG_MODE environment variable (%q) overrides xdebug.mode (%q) and has no trace", f.ModeEnv, f.ModeINI),
			"set XDEBUG_MODE to include trace (e.g. debug,trace) in the service environment, or let legacy-map setup do it")
	default:
		add("mode", StatusFail, fmt.Sprintf("xdebug.mode=%q has no trace", mode), "add trace to xdebug.mode (legacy-map setup does it without touching project files)")
	}

	if len(f.Renamed) > 0 {
		add("renamed settings", StatusFail, "XDebug 2 settings ignored by XDebug 3: "+strings.Join(f.Renamed, ", "),
			"use the XDebug 3 names: xdebug.output_dir instead of xdebug.trace_output_dir (see xdebug.org/docs/upgrade_guide)")
	} else {
		add("renamed settings", StatusOK, "no XDebug 2 setting in use", "")
	}

	if f.Format == "1" {
		add("format", StatusOK, "xdebug.trace_format=1", "")
	} else {
		add("format", StatusFail, fmt.Sprintf("xdebug.trace_format=%q: legacy-map reads the computerized format only", f.Format), "set xdebug.trace_format=1")
	}

	if f.CollectReturn == "1" {
		add("returns", StatusOK, "xdebug.collect_return=1", "")
	} else {
		add("returns", StatusWarn, "xdebug.collect_return is off: traces carry no return value", "set xdebug.collect_return=1")
	}

	if strings.Contains(f.Name, "%R") {
		add("file name", StatusOK, "xdebug.trace_output_name="+f.Name, "")
	} else {
		add("file name", StatusWarn, fmt.Sprintf("xdebug.trace_output_name=%q has no %%R: trigger_trace cannot match a trace to its run id", f.Name), "use xdebug.trace_output_name=trace.%c.%R.%u")
	}

	switch f.Start {
	case "trigger", "default":
		add("trigger", StatusOK, "xdebug.start_with_request="+f.Start+": traces start on XDEBUG_TRACE only", "")
	case "1", "yes":
		add("trigger", StatusWarn, "xdebug.start_with_request=yes: every request is traced (disk, and concurrent traces)", "use start_with_request=trigger; keep the step debugger on with XDEBUG_SESSION in the environment (legacy-map setup does both)")
	default:
		add("trigger", StatusWarn, fmt.Sprintf("xdebug.start_with_request=%q: triggers may be ignored", f.Start), "use start_with_request=trigger")
	}

	if strings.Contains(f.FrankenPHPConfig, "worker") {
		if !hasMode(mode, "trace") || mode == "off" {
			add("worker", StatusFail, "FrankenPHP worker mode is on and XDebug is off or without trace in this service", "trace in the classic (non-worker) service, or enable XDEBUG_MODE=debug,trace; per-request tracing in worker mode comes with the runtime of tranche 2")
		} else {
			add("worker", StatusWarn, "FrankenPHP worker mode: XDebug decides to trace once per worker, not per request, so XDEBUG_TRACE triggers are ignored", "trace in classic mode for now; per request tracing in worker mode comes with the runtime of tranche 2")
		}
	} else {
		add("worker", StatusOK, "no FrankenPHP worker in this service", "")
	}

	if f.ProbeVisible != nil {
		if *f.ProbeVisible {
			add("trace directory", StatusOK, fmt.Sprintf("%s in the container is %s on the host", f.OutputDir, f.HostTraceDir), "")
		} else {
			add("trace directory", StatusFail, fmt.Sprintf("a file written to %s in the container does not appear in %s on the host", f.OutputDir, f.HostTraceDir),
				fmt.Sprintf("mount %s on %s (legacy-map setup does it), or serve the directory the container really writes to", f.HostTraceDir, f.OutputDir))
		}
	}

	switch {
	case f.CacheContainer == "":
		add("symfony cache", StatusWarn, fmt.Sprintf("no compiled container in var/cache/%s: the first traced request will compile it (about x120 calls)", f.AppEnv),
			"run bin/console cache:warmup first (run, trace_command and trigger_trace warm up by default)")
	case f.CacheStale:
		add("symfony cache", StatusWarn, "configuration newer than the compiled container: the next request recompiles it", "run bin/console cache:warmup first (run, trace_command and trigger_trace warm up by default)")
	default:
		add("symfony cache", StatusOK, "compiled container is up to date ("+f.CacheContainer+")", "")
	}
	return checks
}

func Failed(checks []Check) bool {
	for _, c := range checks {
		if c.Status == StatusFail {
			return true
		}
	}
	return false
}
