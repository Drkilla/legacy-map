package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/drkilla/legacy-map/internal/calltree"
	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/parser"
	"github.com/drkilla/legacy-map/internal/runner"
	"github.com/drkilla/legacy-map/internal/watcher"
	"github.com/spf13/cobra"
)

var runCmd = &cobra.Command{
	Use:   "run [flags] -- <php command> [args...]",
	Short: "Run a PHP command (CLI, PHPUnit test, consumer) with XDebug tracing and print its filtered call tree",
	Long: `Run a PHP command with XDebug tracing forced on for that process only, then ingest
the trace like serve does (masked artifact kept, raw .xt deleted unless --keep-raw).

  legacy-map run -- php vendor/bin/phpunit --filter DeleteOrderItemFromCartTest
  legacy-map run --compose-service php -- php bin/console app:cart:recalculate 7

The command must start with php (or be a PHP script with a php shebang): the XDebug
settings are passed as php -d flags, so no ini file of the project is touched.
The exit code of the traced command is returned.`,
	Args:          cobra.MinimumNArgs(1),
	RunE:          runRun,
	SilenceErrors: true,
	SilenceUsage:  true,
}

var ingestCmd = &cobra.Command{
	Use:   "ingest <file.xt|file.xt.gz>...",
	Short: "Ingest trace files produced outside legacy-map: masked artifact kept, raw file deleted unless --keep-raw",
	Args:  cobra.MinimumNArgs(1),
	RunE:  runIngest,
}

var (
	flagRunTraceDir       string
	flagComposeService    string
	flagContainerTraceDir string
	flagRunWait           int
	flagWarmup            string
)

func init() {
	runCmd.Flags().StringVar(&flagRunTraceDir, "trace-dir", "./xdebug-traces",
		"Host directory where the trace lands (mounted on --container-trace-dir with --compose-service)")
	runCmd.Flags().StringVar(&flagComposeService, "compose-service", "",
		"Run the command in this Docker Compose service (docker compose exec -T)")
	runCmd.Flags().StringVar(&flagContainerTraceDir, "container-trace-dir", "/tmp/xdebug-traces",
		"Trace directory inside the container (with --compose-service)")
	runCmd.Flags().IntVar(&flagRunWait, "wait", 10,
		"Seconds to wait for the trace file once the command has exited")
	runCmd.Flags().StringVar(&flagWarmup, "warmup", "auto",
		"Untraced warm-up before tracing: auto (bin/console cache:warmup in the env of the command, when bin/console exists), none, or a command")
}

func looksLikePHPUnit(args []string) bool {
	for _, a := range args {
		if strings.Contains(filepath.Base(a), "phpunit") {
			return true
		}
	}
	return false
}

func runRun(cmd *cobra.Command, args []string) error {
	if flagReveal && len(flagFocus) == 0 {
		return fmt.Errorf("--reveal shows strings inside focused calls only: add --focus=<Class::method>")
	}
	hostDir, err := filepath.Abs(flagRunTraceDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(hostDir, 0o755); err != nil {
		return fmt.Errorf("trace directory %s: %w", hostDir, err)
	}

	presets := flagPreset
	if looksLikePHPUnit(args) && !containsString(presets, "phpunit") {
		presets = append(append([]string(nil), presets...), "phpunit")
	}
	cfg, err := buildFilterConfigWith(presets)
	if err != nil {
		return err
	}

	warmup(args)

	runID := watcher.NewRunID()
	c, err := runner.Build(runner.Spec{
		Argv:              args,
		ComposeService:    flagComposeService,
		HostTraceDir:      hostDir,
		ContainerTraceDir: flagContainerTraceDir,
		RunID:             runID,
	})
	if err != nil {
		return err
	}
	c.Stdin = os.Stdin
	c.Stdout = os.Stderr
	c.Stderr = os.Stderr
	fmt.Fprintf(os.Stderr, "▶ run %s: %s\n", runID, strings.Join(c.Args, " "))

	exitCode := 0
	if err := c.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return fmt.Errorf("start %s: %w", c.Args[0], err)
		}
		exitCode = exitErr.ExitCode()
	}

	path, ok := waitForRunTrace(hostDir, runID, time.Duration(flagRunWait)*time.Second)
	if !ok {
		where := "the local php"
		if flagComposeService != "" {
			where = fmt.Sprintf("service %q (and %s must be mounted on %s)", flagComposeService, flagContainerTraceDir, hostDir)
		}
		return fmt.Errorf("no trace %s.xt appeared in %s within %ds after the command exited (status %d): XDebug must be loaded by %s — check with php -m | grep -i xdebug, or run legacy-map doctor",
			runner.TraceName(runID), hostDir, flagRunWait, exitCode, where)
	}

	result, err := ingestTraceFile(path, cfg, buildOptions(), flagKeepRaw)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "✓ Run %s traced (command exit status %d)\n", runID, exitCode)
	if err := printResult(result); err != nil {
		return err
	}
	if exitCode != 0 {
		return exitCodeError(exitCode)
	}
	return nil
}

func warmup(args []string) {
	var argv []string
	switch flagWarmup {
	case "none", "":
		return
	case "auto":
		wd, _ := os.Getwd()
		argv = runner.SymfonyWarmup(wd, args)
	default:
		argv = strings.Fields(flagWarmup)
	}
	if len(argv) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "▶ warm-up (untraced): %s\n", strings.Join(argv, " "))
	c := runner.Plain(context.Background(), flagComposeService, argv)
	c.Stdout = os.Stderr
	c.Stderr = os.Stderr
	start := time.Now()
	if err := c.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "⚠ warm-up failed (%v): the trace may include a container compilation\n", err)
		return
	}
	fmt.Fprintf(os.Stderr, "✓ warm-up done in %s\n", time.Since(start).Round(time.Millisecond))
}

func waitForRunTrace(hostDir, runID string, wait time.Duration) (string, bool) {
	deadline := time.Now().Add(wait)
	for {
		if path, ok := runner.TraceFile(hostDir, runID); ok && watcher.HasTraceEnd(path) {
			return path, true
		}
		if time.Now().After(deadline) {
			return runner.TraceFile(hostDir, runID)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func runIngest(cmd *cobra.Command, args []string) error {
	cfg, err := buildFilterConfig()
	if err != nil {
		return err
	}
	for _, path := range args {
		result, err := ingestTraceFile(path, cfg, buildOptions(), flagKeepRaw)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "✓ Ingested %s → %s\n", watcher.MaskedName(path), result.TraceFile)
		if err := printResult(result); err != nil {
			return err
		}
	}
	return nil
}

func ingestTraceFile(path string, cfg *filter.Config, opts *calltree.BuildOptions, keepRaw bool) (*calltree.TraceResult, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	traceStart, _ := parser.ReadTraceStart(path)
	result, err := parseTraceFile(path, cfg, opts)
	if err != nil {
		return nil, err
	}
	if !watcher.HasTraceEnd(path) {
		result.Incomplete = true
		result.Warnings = append(result.Warnings, "no TRACE END: partial trace, the raw file is kept")
		keepRaw = true
	}
	key := watcher.ArtifactKey(path, traceStart)
	if _, err := watcher.RetainArtifact(filepath.Dir(path), path, key, info.ModTime(), result, keepRaw); err != nil {
		fmt.Fprintf(os.Stderr, "⚠ %v — raw trace kept\n", err)
	}
	return result, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
