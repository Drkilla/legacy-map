package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/drkilla/legacy-map/internal/overlay"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Setup XDebug tracing for a PHP/Symfony project",
	RunE:  runInit,
}

var (
	flagInitDocker    bool
	flagInitTraceDir  string
	flagInitService   string
	flagInitSkipCheck bool
)

func init() {
	initCmd.Flags().BoolVar(&flagInitDocker, "docker", false,
		"Force Docker mode (auto-detected by default)")
	initCmd.Flags().StringVar(&flagInitTraceDir, "trace-dir", "/tmp/xdebug-traces",
		"XDebug trace output directory inside PHP environment")
	initCmd.Flags().StringVar(&flagInitService, "service", "",
		"Docker Compose service name for PHP (auto-detected by default)")
	initCmd.Flags().BoolVar(&flagInitSkipCheck, "skip-check", false,
		"Skip XDebug installation check")

	rootCmd.AddCommand(initCmd)
}

const xdebugINITemplate = `; legacy-map XDebug trace configuration
; Copy this file to your PHP conf.d directory
; Docker: COPY xdebug-trace.ini /usr/local/etc/php/conf.d/99-xdebug-trace.ini
; Local: cp xdebug-trace.ini $(php -i | grep "Scan this dir" | cut -d'>' -f2 | tr -d ' ')/99-xdebug-trace.ini

xdebug.mode=trace
xdebug.trace_format=1
xdebug.output_dir=%s
xdebug.trace_output_name=trace.%%c.%%R.%%u
xdebug.start_with_request=trigger
xdebug.collect_return=1
xdebug.collect_assignments=0
; Optional: legacy-map reads .xt.gz too, but raw .xt files are easier to inspect
xdebug.use_compression=0
`

const claudeMDSnippet = `
## Tracing & Flow Analysis

This project has the legacy-map MCP server connected.
For any question about "what happens when...", "trace the flow of...",
or any execution flow analysis: use the legacy-map MCP tools
(trigger_trace, list_traces, get_last_trace, get_trace_by_uri)
INSTEAD OF reading source code statically.

trigger_trace makes a real HTTP request with XDebug tracing enabled
and returns the filtered application-level call tree.
`

func runInit(cmd *cobra.Command, args []string) error {
	traceDir := flagInitTraceDir

	// --- Phase 1: Detect environment ---
	fmt.Fprintln(os.Stderr, "🔍 Detecting environment...")

	isDocker, composeFile := detectDocker(flagInitDocker)
	if isDocker && composeFile != "" {
		fmt.Fprintf(os.Stderr, "✓ Docker environment detected (%s)\n", composeFile)
	} else if isDocker {
		fmt.Fprintln(os.Stderr, "✓ Docker mode (forced via --docker)")
	} else {
		fmt.Fprintln(os.Stderr, "ℹ No Docker Compose file detected — assuming local PHP")
	}

	// --- Phase 2: Detect PHP service (Docker) ---
	dockerService := flagInitService
	if isDocker && dockerService == "" {
		dockerService = detectPHPService()
		if dockerService != "" {
			fmt.Fprintf(os.Stderr, "✓ PHP service: %s\n", dockerService)
		} else {
			fmt.Fprintln(os.Stderr, "⚠ Could not detect PHP service name (use --service=NAME)")
		}
	} else if isDocker && dockerService != "" {
		fmt.Fprintf(os.Stderr, "✓ PHP service: %s (via --service)\n", dockerService)
	}

	// --- Phase 3: Check XDebug ---
	if !flagInitSkipCheck {
		xdebugVersion, status := checkXdebug(isDocker, dockerService)
		switch status {
		case xdebugInstalled:
			if xdebugVersion != "" {
				fmt.Fprintf(os.Stderr, "✓ XDebug %s installed\n", xdebugVersion)
			} else {
				fmt.Fprintln(os.Stderr, "✓ XDebug installed")
			}
		case xdebugMissing:
			printXdebugMissing(isDocker, dockerService)
			return nil // stop here, user needs to install first
		case xdebugCheckFailed:
			fmt.Fprintln(os.Stderr, "⚠ Could not check XDebug (PHP not accessible). Use --skip-check to continue anyway.")
		}
	} else {
		fmt.Fprintln(os.Stderr, "⏭ Skipping XDebug check (--skip-check)")
	}

	root, err := os.Getwd()
	if err != nil {
		return err
	}
	stateDir, err := overlay.StateDirFor(root)
	if err != nil {
		return err
	}
	hostTraceDir := filepath.Join(stateDir, "traces")
	if err := os.MkdirAll(hostTraceDir, 0o777); err != nil {
		return fmt.Errorf("create trace directory: %w", err)
	}
	iniPath := filepath.Join(stateDir, overlay.ININame)
	if err := os.WriteFile(iniPath, []byte(renderXdebugINI(traceDir)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", iniPath, err)
	}

	fmt.Fprintln(os.Stderr)
	fmt.Fprintf(os.Stderr, "✓ XDebug trace config written to %s (outside the project: no project file is modified)\n", iniPath)
	fmt.Fprintf(os.Stderr, "✓ Trace directory: %s\n", hostTraceDir)
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "📋 Next steps:")
	fmt.Fprintln(os.Stderr)
	if isDocker {
		svc := dockerService
		if svc == "" {
			svc = "<service>"
		}
		fmt.Fprintf(os.Stderr, "  1. Apply the overlay (docker compose override kept outside the project, undone by teardown):\n")
		fmt.Fprintf(os.Stderr, "     legacy-map setup --service %s\n", svc)
	} else {
		fmt.Fprintln(os.Stderr, "  1. Load the config in your local PHP (outside the project):")
		fmt.Fprintf(os.Stderr, "     PHP_INI_SCAN_DIR=\":%s\" php …   or copy %s into the conf.d directory of php -i\n", stateDir, iniPath)
	}
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  2. Connect Claude Code:")
	fmt.Fprintf(os.Stderr, "     legacy-map setup-mcp %s\n", hostTraceDir)
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  3. Trace a request or a command:")
	fmt.Fprintln(os.Stderr, `     curl "http://localhost:8000/your-route?XDEBUG_TRACE=1"`)
	fmt.Fprintln(os.Stderr, "     legacy-map run -- php vendor/bin/phpunit --filter YourTest")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "💡 Add this to your project's CLAUDE.md for best results:")
	fmt.Fprint(os.Stderr, claudeMDSnippet)

	return nil
}

func renderXdebugINI(traceDir string) string {
	return fmt.Sprintf(xdebugINITemplate, traceDir)
}

type xdebugStatus int

const (
	xdebugInstalled xdebugStatus = iota
	xdebugMissing
	xdebugCheckFailed
)

func detectDocker(forced bool) (bool, string) {
	if forced {
		return true, ""
	}
	for _, f := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yaml", "compose.yml"} {
		if _, err := os.Stat(f); err == nil {
			return true, f
		}
	}
	return false, ""
}

func detectPHPService() string {
	output, err := dockerExec("", "compose", "ps", "--services")
	if err != nil {
		return ""
	}
	return pickPHPService(output)
}

func pickPHPService(output string) string {
	services := strings.Split(strings.TrimSpace(output), "\n")
	candidates := []string{"php", "app", "php-fpm", "fpm", "web", "api"}

	for _, candidate := range candidates {
		for _, svc := range services {
			svc = strings.TrimSpace(svc)
			if strings.Contains(strings.ToLower(svc), candidate) {
				return svc
			}
		}
	}
	return ""
}

func checkXdebug(isDocker bool, dockerService string) (version string, status xdebugStatus) {
	var cmd *exec.Cmd
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if isDocker {
		if dockerService == "" {
			return "", xdebugCheckFailed
		}
		cmd = exec.CommandContext(ctx, "docker", "compose", "exec", "-T", dockerService, "php", "-m")
	} else {
		cmd = exec.CommandContext(ctx, "php", "-m")
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", xdebugCheckFailed
	}

	outStr := string(output)
	if !strings.Contains(strings.ToLower(outStr), "xdebug") {
		return "", xdebugMissing
	}

	// Try to get version
	ver := extractXdebugVersion(isDocker, dockerService)
	return ver, xdebugInstalled
}

func extractXdebugVersion(isDocker bool, dockerService string) string {
	var cmd *exec.Cmd
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if isDocker {
		cmd = exec.CommandContext(ctx, "docker", "compose", "exec", "-T", dockerService, "php", "-r", "echo phpversion('xdebug');")
	} else {
		cmd = exec.CommandContext(ctx, "php", "-r", "echo phpversion('xdebug');")
	}

	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	ver := strings.TrimSpace(string(output))
	if matched, _ := regexp.MatchString(`^\d+\.\d+`, ver); matched {
		return ver
	}
	return ""
}

func printXdebugMissing(isDocker bool, dockerService string) {
	svc := dockerService
	if svc == "" {
		svc = "php"
	}

	fmt.Fprintln(os.Stderr)

	if isDocker {
		fmt.Fprintf(os.Stderr, "✗ XDebug is NOT installed in container %q\n", svc)
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "📦 Install XDebug first:")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "  Add to your Dockerfile:")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "    RUN pecl install xdebug && docker-php-ext-enable xdebug")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "  If using Alpine:")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "    RUN apk add --no-cache $PHPIZE_DEPS \\")
		fmt.Fprintln(os.Stderr, "        && pecl install xdebug \\")
		fmt.Fprintln(os.Stderr, "        && docker-php-ext-enable xdebug")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "  Then rebuild:")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "    docker compose build && docker compose up -d")
	} else {
		fmt.Fprintln(os.Stderr, "✗ XDebug is NOT installed")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "📦 Install XDebug first:")
		fmt.Fprintln(os.Stderr)

		switch runtime.GOOS {
		case "linux":
			if _, err := os.Stat("/etc/debian_version"); err == nil {
				fmt.Fprintln(os.Stderr, "    sudo apt-get install php-xdebug")
			} else if _, err := os.Stat("/etc/redhat-release"); err == nil {
				fmt.Fprintln(os.Stderr, "    sudo yum install php-xdebug")
			} else {
				fmt.Fprintln(os.Stderr, "    pecl install xdebug")
			}
		case "darwin":
			fmt.Fprintln(os.Stderr, "    pecl install xdebug")
		default:
			fmt.Fprintln(os.Stderr, "    pecl install xdebug")
		}
	}

	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  Then re-run:")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "    legacy-map init")
}
