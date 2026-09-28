package doctor

import (
	"strings"
	"testing"
)

func healthy() Facts {
	visible := true
	return Facts{
		Loaded: true, Version: "3.5.3", ModeINI: "debug,trace", Start: "trigger", OutputDir: "/tmp/xdebug-traces",
		Format: "1", Name: "trace.%c.%R.%u", CollectReturn: "1", Compression: "0", AppEnv: "dev",
		CacheContainer: "var/cache/dev/App_KernelDevDebugContainer.php", ProbeVisible: &visible,
	}
}

func find(checks []Check, name string) Check {
	for _, c := range checks {
		if c.Name == name {
			return c
		}
	}
	return Check{}
}

func TestEvaluate_Healthy(t *testing.T) {
	for _, c := range Evaluate(healthy()) {
		if c.Status != StatusOK {
			t.Errorf("healthy setup should pass, got %+v", c)
		}
	}
}

func TestEvaluate_ReproducedFailures(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Facts)
		check  string
		status string
		fix    string
	}{
		{"xdebug missing", func(f *Facts) { f.Loaded = false }, "xdebug", StatusFail, "install"},
		{"mode without trace", func(f *Facts) { f.ModeINI = "debug" }, "mode", StatusFail, "trace"},
		{"env overrides mode", func(f *Facts) { f.ModeEnv = "debug" }, "mode", StatusFail, "XDEBUG_MODE"},
		{"format 0", func(f *Facts) { f.Format = "0" }, "format", StatusFail, "xdebug.trace_format=1"},
		{"no return values", func(f *Facts) { f.CollectReturn = "0" }, "returns", StatusWarn, "xdebug.collect_return=1"},
		{"name without %R", func(f *Facts) { f.Name = "trace.%c" }, "file name", StatusWarn, "%R"},
		{"renamed setting", func(f *Facts) { f.Renamed = []string{"xdebug.trace_output_dir"} }, "renamed settings", StatusFail, "xdebug.output_dir"},
		{"start yes", func(f *Facts) { f.Start = "1" }, "trigger", StatusWarn, "trigger"},
		{"worker with xdebug off", func(f *Facts) { f.FrankenPHPConfig = "worker ./public/index.php"; f.ModeEnv = "off" }, "worker", StatusFail, "worker"},
		{"worker with trace", func(f *Facts) { f.FrankenPHPConfig = "worker ./public/index.php" }, "worker", StatusWarn, "per request"},
		{"traces not visible on the host", func(f *Facts) { v := false; f.ProbeVisible = &v }, "trace directory", StatusFail, "mount"},
		{"cold cache", func(f *Facts) { f.CacheContainer = "" }, "symfony cache", StatusWarn, "cache:warmup"},
		{"stale cache", func(f *Facts) { f.CacheStale = true }, "symfony cache", StatusWarn, "cache:warmup"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := healthy()
			c.mutate(&f)
			got := find(Evaluate(f), c.check)
			if got.Status != c.status {
				t.Fatalf("check %q status = %q, want %q (%+v)", c.check, got.Status, c.status, got)
			}
			if !strings.Contains(got.Detail+" "+got.Fix, c.fix) {
				t.Fatalf("check %q should mention %q, got %+v", c.check, c.fix, got)
			}
		})
	}
}

func TestParseFacts(t *testing.T) {
	out := "Xdebug: [Config] The setting 'xdebug.trace_output_dir' has been renamed, see the upgrading guide\n" +
		"Xdebug: [Step Debug] Could not connect to debugging client.\n" +
		`{"loaded":true,"version":"3.5.3","mode_env":"","mode_ini":"trace","start":"trigger","output_dir":"/tmp","format":"1","name":"trace.%c.%R.%u","collect_return":"1","compression":"0","frankenphp_config":"","app_env":"dev","cache_container":"","cache_stale":false}` + "\n"
	f, err := ParseFacts(out)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Loaded || f.OutputDir != "/tmp" || len(f.Renamed) != 1 || f.Renamed[0] != "xdebug.trace_output_dir" {
		t.Fatalf("got %+v", f)
	}
}

func TestParseFacts_XdebugMessageAfterTheFacts(t *testing.T) {
	out := "\n" + `{"loaded":true,"version":"3.5.3","mode_env":"","mode_ini":"debug","start":"1","output_dir":"/tmp","format":"0","name":"trace.%c","collect_return":"0","compression":"0","frankenphp_config":"","app_env":"dev","cache_container":"","cache_stale":false}` +
		"Xdebug: [Step Debug] Could not connect to debugging client. Tried: host.docker.internal:9003 (through xdebug.client_host/xdebug.client_port).\n\n"
	f, err := ParseFacts(out)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Loaded || f.ModeINI != "debug" || f.Start != "1" {
		t.Fatalf("got %+v", f)
	}
}
