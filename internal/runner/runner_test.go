package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testRunID = "lm-00112233445566aa"

func TestBuild_LocalPHP(t *testing.T) {
	cmd, err := Build(Spec{Argv: []string{"php", "vendor/bin/phpunit", "--filter", "DeleteOrderItemFromCartTest"}, HostTraceDir: "/tmp/traces", RunID: testRunID})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(cmd.Args, " ")
	for _, want := range []string{
		"php -d xdebug.mode=trace",
		"-d xdebug.start_with_request=trigger",
		"-d xdebug.trace_format=1",
		"-d xdebug.collect_return=1",
		"-d xdebug.use_compression=0",
		"-d xdebug.output_dir=/tmp/traces",
		"-d xdebug.trace_output_name=lm-run." + testRunID,
		"vendor/bin/phpunit --filter DeleteOrderItemFromCartTest",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("command %q misses %q", got, want)
		}
	}
	env := strings.Join(cmd.Env, " ")
	if !strings.Contains(env, "XDEBUG_MODE=trace") || !strings.Contains(env, "XDEBUG_TRIGGER="+testRunID) {
		t.Errorf("env %q misses the XDebug overrides", env)
	}
}

func TestBuild_ComposeService(t *testing.T) {
	cmd, err := Build(Spec{Argv: []string{"php", "bin/console", "app:cart:recalculate", "7"}, ComposeService: "php", HostTraceDir: "/host/traces", ContainerTraceDir: "/tmp/xdebug-traces", RunID: testRunID})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(cmd.Args, " ")
	prefix := "docker compose exec -T -e XDEBUG_MODE=trace -e XDEBUG_TRIGGER=" + testRunID + " php php -d xdebug.mode=trace"
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("got %q, want prefix %q", got, prefix)
	}
	if !strings.Contains(got, "-d xdebug.output_dir=/tmp/xdebug-traces") || !strings.HasSuffix(got, "bin/console app:cart:recalculate 7") {
		t.Fatalf("got %q", got)
	}
}

func TestBuild_PHPScriptWithShebangGetsPHPPrefix(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "phpunit")
	os.WriteFile(script, []byte("#!/usr/bin/env php\n<?php\n"), 0755)
	cmd, err := Build(Spec{Argv: []string{script, "--filter", "X"}, HostTraceDir: "/tmp/t", RunID: testRunID})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Args[0] != "php" || cmd.Args[len(cmd.Args)-3] != script {
		t.Fatalf("expected php prefix, got %v", cmd.Args)
	}
}

func TestBuild_RejectsCommandsItCannotTrace(t *testing.T) {
	_, err := Build(Spec{Argv: []string{"make", "test"}, HostTraceDir: "/tmp/t", RunID: testRunID})
	if err == nil || !strings.Contains(err.Error(), "php") {
		t.Fatalf("expected an error telling to start with php, got %v", err)
	}
}

func TestTraceFile(t *testing.T) {
	dir := t.TempDir()
	if _, ok := TraceFile(dir, testRunID); ok {
		t.Fatal("no file yet")
	}
	os.WriteFile(filepath.Join(dir, "lm-run."+testRunID+".xt.gz"), []byte("x"), 0644)
	if p, ok := TraceFile(dir, testRunID); !ok || !strings.HasSuffix(p, ".xt.gz") {
		t.Fatalf("got %q %v", p, ok)
	}
}
