package overlay

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStateDirFor_IsOutsideTheProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LEGACY_MAP_HOME", home)
	d, err := StateDirFor("/work/octopus")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d, home) || !strings.Contains(filepath.Base(d), "octopus-") {
		t.Fatalf("state dir %q should live under %q and be named after the project", d, home)
	}
	other, _ := StateDirFor("/work/octopus-worktree-b")
	if other == d {
		t.Fatal("two worktrees must get two state dirs")
	}
}

func TestRenderINI(t *testing.T) {
	ini := RenderINI(Plan{ContainerTraceDir: "/tmp/xdebug-traces", KeepDebug: true})
	for _, want := range []string{
		"xdebug.mode=debug,trace\n",
		"xdebug.start_with_request=trigger\n",
		"xdebug.output_dir=/tmp/xdebug-traces\n",
		"xdebug.trace_format=1\n",
		"xdebug.trace_output_name=trace.%c.%R.%u\n",
		"xdebug.collect_return=1\n",
		"xdebug.use_compression=0\n",
	} {
		if !strings.Contains(ini, want) {
			t.Errorf("ini misses %q:\n%s", want, ini)
		}
	}
	if ini := RenderINI(Plan{ContainerTraceDir: "/t"}); !strings.Contains(ini, "xdebug.mode=trace\n") {
		t.Errorf("without debug the mode is trace only:\n%s", ini)
	}
}

func TestRenderComposeOverride(t *testing.T) {
	y := RenderComposeOverride(Plan{
		Service: "php", StateDir: "/s", TraceDir: "/s/traces", ContainerTraceDir: "/tmp/xdebug-traces",
		ScanDir: "/usr/local/etc/php/conf.d", KeepDebug: true, DebugSession: "PHPSTORM",
	})
	for _, want := range []string{
		"services:\n  php:\n",
		`XDEBUG_MODE: "debug,trace"`,
		`XDEBUG_SESSION: "PHPSTORM"`,
		"- /s/xdebug.ini:/usr/local/etc/php/conf.d/zz-legacy-map.ini:ro",
		"- /s/traces:/tmp/xdebug-traces",
	} {
		if !strings.Contains(y, want) {
			t.Errorf("override misses %q:\n%s", want, y)
		}
	}
}

func TestResolveScanDir_LastNonEmptyElement(t *testing.T) {
	for value, want := range map[string]string{
		":/x":                              "/x",
		"/a:/b":                            "/b",
		"/x:":                              "/x",
		"/x":                               "/x",
		" :/usr/local/etc/php/app.conf.d ": "/usr/local/etc/php/app.conf.d",
	} {
		got, err := ResolveScanDir(value)
		if err != nil || got != want {
			t.Errorf("ResolveScanDir(%q) = %q, %v; want %q", value, got, err, want)
		}
	}
}

func TestResolveScanDir_NoDirectoryIsAnError(t *testing.T) {
	for _, value := range []string{"", "   ", "(none)", ":", "::"} {
		if got, err := ResolveScanDir(value); err == nil {
			t.Errorf("ResolveScanDir(%q) = %q, want an error: PHP names no directory where a mounted ini would be loaded", value, got)
		}
	}
}

func TestDetectComposeFiles(t *testing.T) {
	dir := t.TempDir()
	if got := DetectComposeFiles(dir, ""); got != nil {
		t.Fatalf("no compose file expected, got %v", got)
	}
	os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services: {}\n"), 0644)
	os.WriteFile(filepath.Join(dir, "compose.override.yml"), []byte("services: {}\n"), 0644)
	got := DetectComposeFiles(dir, "")
	if len(got) != 2 || filepath.Base(got[0]) != "compose.yaml" || filepath.Base(got[1]) != "compose.override.yml" {
		t.Fatalf("got %v", got)
	}
	got = DetectComposeFiles(dir, "a.yml:b.yml")
	if len(got) != 2 || got[0] != filepath.Join(dir, "a.yml") || got[1] != filepath.Join(dir, "b.yml") {
		t.Fatalf("COMPOSE_FILE should win, got %v", got)
	}
}

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "e2e@example.invalid"}, {"config", "user.name", "e2e"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("v1\n"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-qm", "init").Run()
	return dir
}

func TestProof(t *testing.T) {
	dir := gitRepo(t)
	before, err := TakeProof(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := TakeProof(dir)
	if before != again {
		t.Fatal("proof should be stable")
	}
	os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("v2\n"), 0644)
	after, _ := TakeProof(dir)
	if before == after {
		t.Fatal("a tracked change must change the proof")
	}
}
