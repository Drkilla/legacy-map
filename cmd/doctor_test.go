package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const healthyFacts = `{"loaded":true,"version":"3.5.3","mode_env":"","mode_ini":"debug,trace","start":"trigger","output_dir":"/tmp/xdebug-traces","format":"1","name":"trace.%c.%R.%u","collect_return":"1","compression":"0","frankenphp_config":"","app_env":"dev","cache_container":"var/cache/dev/App_KernelDevDebugContainer.php","cache_stale":false}`

func fakeDoctorDocker(t *testing.T, facts string, hostDir string, mounted bool) {
	t.Helper()
	orig := dockerExec
	dockerExec = func(dir string, args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "touch") {
			if mounted {
				name := args[len(args)-1]
				os.WriteFile(filepath.Join(hostDir, filepath.Base(name)), nil, 0644)
			}
			return "", nil
		}
		if strings.Contains(joined, "rm -f") {
			return "", nil
		}
		return "Xdebug: [Step Debug] Could not connect to debugging client.\n" + facts + "\n", nil
	}
	t.Cleanup(func() { dockerExec = orig })
}

func TestDoctor_Healthy(t *testing.T) {
	host := t.TempDir()
	fakeDoctorDocker(t, healthyFacts, host, true)
	flagDoctorService, flagDoctorTraceDir, flagDoctorJSON = "php", host, false
	out := captureStdout(t, func() {
		if err := runDoctor(doctorCmd, nil); err != nil {
			t.Fatalf("healthy setup should pass: %v", err)
		}
	})
	if !strings.Contains(out, "✓ trace directory") {
		t.Fatalf("expected the trace directory probe to pass:\n%s", out)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(host, ".legacy-map-probe-*")); len(leftovers) != 0 {
		t.Fatalf("probe file left behind: %v", leftovers)
	}
}

func TestDoctor_TraceDirectoryNotMounted(t *testing.T) {
	host := t.TempDir()
	fakeDoctorDocker(t, healthyFacts, host, false)
	flagDoctorService, flagDoctorTraceDir, flagDoctorJSON = "php", host, false
	var err error
	out := captureStdout(t, func() { err = runDoctor(doctorCmd, nil) })
	if err == nil || !strings.Contains(out, "✗ trace directory") || !strings.Contains(out, host) {
		t.Fatalf("expected a failing trace directory check naming %s, got err=%v:\n%s", host, err, out)
	}
}
