package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/drkilla/legacy-map/internal/overlay"
)

func TestDetectDocker(t *testing.T) {
	t.Run("forced", func(t *testing.T) {
		isDocker, file := detectDocker(true)
		if !isDocker {
			t.Fatal("expected docker=true when forced")
		}
		if file != "" {
			t.Fatalf("expected empty file when forced, got %q", file)
		}
	})

	t.Run("docker-compose.yml present", func(t *testing.T) {
		dir := t.TempDir()
		origDir, _ := os.Getwd()
		os.Chdir(dir)
		defer os.Chdir(origDir)

		os.WriteFile("docker-compose.yml", []byte("version: '3'\n"), 0644)

		isDocker, file := detectDocker(false)
		if !isDocker {
			t.Fatal("expected docker=true")
		}
		if file != "docker-compose.yml" {
			t.Fatalf("expected docker-compose.yml, got %q", file)
		}
	})

	t.Run("compose.yaml present", func(t *testing.T) {
		dir := t.TempDir()
		origDir, _ := os.Getwd()
		os.Chdir(dir)
		defer os.Chdir(origDir)

		os.WriteFile("compose.yaml", []byte("services:\n"), 0644)

		isDocker, file := detectDocker(false)
		if !isDocker {
			t.Fatal("expected docker=true")
		}
		if file != "compose.yaml" {
			t.Fatalf("expected compose.yaml, got %q", file)
		}
	})

	t.Run("no compose file", func(t *testing.T) {
		dir := t.TempDir()
		origDir, _ := os.Getwd()
		os.Chdir(dir)
		defer os.Chdir(origDir)

		isDocker, file := detectDocker(false)
		if isDocker {
			t.Fatal("expected docker=false")
		}
		if file != "" {
			t.Fatalf("expected empty file, got %q", file)
		}
	})
}

func TestPrintXdebugMissing(t *testing.T) {
	// Capture stderr by redirecting to a pipe
	t.Run("docker mode", func(t *testing.T) {
		r, w, _ := os.Pipe()
		oldStderr := os.Stderr
		os.Stderr = w
		defer func() { os.Stderr = oldStderr }()

		printXdebugMissing(true, "php-custom")
		w.Close()

		buf := make([]byte, 4096)
		n, _ := r.Read(buf)
		output := string(buf[:n])

		if !strings.Contains(output, `"php-custom"`) {
			t.Fatal("expected service name in output")
		}
		if !strings.Contains(output, "pecl install xdebug") {
			t.Fatal("expected pecl install instruction")
		}
		if !strings.Contains(output, "docker-php-ext-enable") {
			t.Fatal("expected docker-php-ext-enable instruction")
		}
		if !strings.Contains(output, "docker compose build") {
			t.Fatal("expected rebuild instruction")
		}
	})

	t.Run("local mode", func(t *testing.T) {
		r, w, _ := os.Pipe()
		oldStderr := os.Stderr
		os.Stderr = w
		defer func() { os.Stderr = oldStderr }()

		printXdebugMissing(false, "")
		w.Close()

		buf := make([]byte, 4096)
		n, _ := r.Read(buf)
		output := string(buf[:n])

		if !strings.Contains(output, "XDebug is NOT installed") {
			t.Fatal("expected missing message")
		}
		// Should contain an install command appropriate for the OS
		if runtime.GOOS == "linux" {
			if _, err := os.Stat("/etc/debian_version"); err == nil {
				if !strings.Contains(output, "apt-get") {
					t.Fatal("expected apt-get on Debian/Ubuntu")
				}
			}
		}
		if !strings.Contains(output, "legacy-map init") {
			t.Fatal("expected re-run instruction")
		}
	})
}

func TestRunInitSkipCheck(t *testing.T) {
	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)
	t.Setenv("LEGACY_MAP_HOME", t.TempDir())

	flagInitDocker = false
	flagInitTraceDir = "/tmp/xdebug-traces"
	flagInitService = ""
	flagInitSkipCheck = true

	if err := runInit(initCmd, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("init must not write into the project, found %v", entries)
	}
	stateDir, _ := overlay.StateDirFor(dir)
	if _, err := os.Stat(filepath.Join(stateDir, overlay.ININame)); err != nil {
		t.Fatalf("xdebug ini not written to the state dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "traces")); err != nil {
		t.Fatalf("trace dir not created in the state dir: %v", err)
	}
}

func TestXdebugINITemplate_UsesXdebug3Settings(t *testing.T) {
	ini := renderXdebugINI("/tmp/xdebug-traces")
	if !strings.Contains(ini, "\nxdebug.output_dir=/tmp/xdebug-traces\n") {
		t.Fatalf("expected xdebug.output_dir, got:\n%s", ini)
	}
	if strings.Contains(ini, "trace_output_dir") {
		t.Fatalf("xdebug.trace_output_dir is ignored by XDebug 3, got:\n%s", ini)
	}
	if !strings.Contains(ini, "\nxdebug.trace_output_name=trace.%c.%R.%u\n") {
		t.Fatalf("expected a per-request unique trace_output_name containing %%R, got:\n%s", ini)
	}
}
