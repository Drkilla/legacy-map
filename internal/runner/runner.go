package runner

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type Spec struct {
	Argv              []string
	ComposeService    string
	HostTraceDir      string
	ContainerTraceDir string
	RunID             string
}

var phpBinary = regexp.MustCompile(`^php(\d+(\.\d+)?)?$`)

func TraceName(runID string) string {
	return "lm-run." + runID
}

func Build(spec Spec) (*exec.Cmd, error) {
	return BuildContext(context.Background(), spec)
}

func BuildContext(ctx context.Context, spec Spec) (*exec.Cmd, error) {
	if len(spec.Argv) == 0 {
		return nil, fmt.Errorf("no command to trace")
	}
	argv, err := phpArgv(spec)
	if err != nil {
		return nil, err
	}
	overrides := []string{"XDEBUG_MODE=trace", "XDEBUG_TRIGGER=" + spec.RunID}

	if spec.ComposeService == "" {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env = append(os.Environ(), overrides...)
		return cmd, nil
	}

	args := []string{"compose", "exec", "-T"}
	for _, o := range overrides {
		args = append(args, "-e", o)
	}
	args = append(args, spec.ComposeService)
	args = append(args, argv...)
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = os.Environ()
	return cmd, nil
}

func Plain(ctx context.Context, service string, argv []string) *exec.Cmd {
	if service == "" {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env = append(os.Environ(), "XDEBUG_MODE=off")
		return cmd
	}
	args := append([]string{"compose", "exec", "-T", "-e", "XDEBUG_MODE=off", service}, argv...)
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = os.Environ()
	return cmd
}

func SymfonyWarmup(workDir string, args []string) []string {
	if _, err := os.Stat(filepath.Join(workDir, "bin", "console")); err != nil {
		return nil
	}
	argv := []string{"php", "bin/console", "cache:warmup"}
	for i, a := range args {
		if strings.Contains(filepath.Base(a), "phpunit") {
			return append(argv, "--env=test")
		}
		if v, ok := strings.CutPrefix(a, "--env="); ok {
			return append(argv, "--env="+v)
		}
		if (a == "-e" || a == "--env") && i+1 < len(args) {
			return append(argv, "--env="+args[i+1])
		}
	}
	return argv
}

func phpArgv(spec Spec) ([]string, error) {
	outputDir := spec.HostTraceDir
	if spec.ComposeService != "" {
		outputDir = spec.ContainerTraceDir
		if outputDir == "" {
			outputDir = "/tmp/xdebug-traces"
		}
	}
	flags := []string{
		"-d", "xdebug.mode=trace",
		"-d", "xdebug.start_with_request=trigger",
		"-d", "xdebug.trace_format=1",
		"-d", "xdebug.collect_return=1",
		"-d", "xdebug.use_compression=0",
		"-d", "xdebug.output_dir=" + outputDir,
		"-d", "xdebug.trace_output_name=" + TraceName(spec.RunID),
	}

	first := spec.Argv[0]
	if phpBinary.MatchString(filepath.Base(first)) {
		out := append([]string{first}, flags...)
		return append(out, spec.Argv[1:]...), nil
	}
	if isPHPScript(first) {
		out := append([]string{"php"}, flags...)
		return append(out, spec.Argv...), nil
	}
	return nil, fmt.Errorf("cannot inject the XDebug settings into %q: start the command with php (e.g. legacy-map run -- php vendor/bin/phpunit)", first)
}

func isPHPScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadString('\n')
	return strings.HasPrefix(line, "#!") && strings.Contains(line, "php")
}

func TraceFile(hostDir, runID string) (string, bool) {
	base := filepath.Join(hostDir, TraceName(runID))
	for _, candidate := range []string{base + ".xt", base + ".xt.gz"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, true
		}
	}
	return "", false
}
