package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakePHP(t *testing.T, fixture string, exitCode int) {
	t.Helper()
	bin := t.TempDir()
	abs, _ := filepath.Abs(fixture)
	script := `#!/usr/bin/env bash
dir=""; name=""
while [ $# -gt 0 ]; do
  case "$1" in
    -d) case "$2" in xdebug.output_dir=*) dir="${2#*=}";; xdebug.trace_output_name=*) name="${2#*=}";; esac; shift 2;;
    *) shift;;
  esac
done
[ "$XDEBUG_MODE" = "trace" ] || { echo "XDEBUG_MODE not set" >&2; exit 90; }
cp "` + abs + `" "$dir/$name.xt"
echo "fake php ran"
exit ` + string(rune('0'+exitCode)) + `
`
	os.WriteFile(filepath.Join(bin, "php"), []byte(script), 0755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func resetRunFlags() {
	flagFocus, flagReveal, flagKeepRaw = nil, false, false
	flagFormat, flagPreset, flagAppNS = "json", nil, nil
}

func TestRun_TracesIngestsAndDeletesRaw(t *testing.T) {
	resetRunFlags()
	defer resetRunFlags()
	fakePHP(t, "../testdata/secrets.xt", 3)
	traces := t.TempDir()

	var runErr error
	out := captureStdout(t, func() {
		rootCmd.SetArgs([]string{"run", "--trace-dir", traces, "--app-ns=App\\", "--format=tree", "--", "php", "bin/console", "app:badge"})
		runErr = rootCmd.Execute()
	})
	if code, ok := runErr.(exitCodeError); !ok || int(code) != 3 {
		t.Fatalf("expected the command exit code 3 to be propagated, got %v", runErr)
	}
	if !strings.Contains(out, `App\Security\BadgeReader->identify`) {
		t.Fatalf("expected the traced call tree, got:\n%s", out)
	}
	if raws, _ := filepath.Glob(filepath.Join(traces, "*.xt")); len(raws) != 0 {
		t.Fatalf("raw trace should be deleted, found %v", raws)
	}
	if arts, _ := filepath.Glob(filepath.Join(traces, ".legacy-map", "artifacts", "*.json")); len(arts) != 1 {
		t.Fatalf("expected one masked artifact, got %v", arts)
	}
}

func TestIngest_DeletesRawAndKeepsMaskedArtifact(t *testing.T) {
	resetRunFlags()
	defer resetRunFlags()
	dir := t.TempDir()
	data, _ := os.ReadFile("../testdata/secrets.xt")
	raw := filepath.Join(dir, "trace.1._api_badges_scan.1790500000.000001.xt")
	os.WriteFile(raw, data, 0644)

	out := captureStdout(t, func() {
		rootCmd.SetArgs([]string{"ingest", "--app-ns=App\\", raw})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("ingest: %v", err)
		}
	})
	if strings.Contains(out, "sk_live_") || strings.Contains(out, "04A1B2C3D4E5F6") {
		t.Fatalf("ingest output leaks secrets:\n%s", out)
	}
	if _, err := os.Stat(raw); !os.IsNotExist(err) {
		t.Fatal("raw trace should be deleted by ingest")
	}
	if arts, _ := filepath.Glob(filepath.Join(dir, ".legacy-map", "artifacts", "*.json")); len(arts) != 1 {
		t.Fatalf("expected one artifact, got %v", arts)
	}
}
