package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/drkilla/legacy-map/internal/overlay"
	"github.com/spf13/cobra"
)

var dockerExec = func(dir string, args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

var dockerOutput = func(dir string, args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

var setupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Enable XDebug tracing on a Docker Compose service without touching any project file",
	Long: `Writes an XDebug ini and a compose override outside the project (in the legacy-map
state directory of this project), then recreates the PHP service with
docker compose -f <project files> -f <override> up -d <service>. The overlay is
rendered in a temporary directory and checked with docker compose config first:
if compose rejects it, nothing is written and the service is not recreated.

Tracing starts on the XDEBUG_TRACE trigger only. If the service had the step
debugger always on (xdebug.mode=debug, start_with_request=yes), it stays on
through XDEBUG_SESSION. legacy-map teardown recreates the service without the
overlay and checks that git status and git diff are byte-identical.`,
	Args: cobra.NoArgs,
	RunE: runSetup,
}

var teardownCmd = &cobra.Command{
	Use:   "teardown",
	Short: "Undo legacy-map setup: recreate the service without the overlay and prove the project is unchanged",
	Args:  cobra.NoArgs,
	RunE:  runTeardown,
}

var (
	flagSetupService           string
	flagSetupTraceDir          string
	flagSetupContainerTraceDir string
	flagSetupKeepDebug         string
	flagSetupNoUp              bool
)

func init() {
	setupCmd.Flags().StringVar(&flagSetupService, "service", "", "PHP service name (auto-detected by default)")
	setupCmd.Flags().StringVar(&flagSetupTraceDir, "trace-dir", "", "Host trace directory (default: <state dir>/traces, outside the project)")
	setupCmd.Flags().StringVar(&flagSetupContainerTraceDir, "container-trace-dir", "/tmp/xdebug-traces", "Trace directory inside the container")
	setupCmd.Flags().StringVar(&flagSetupKeepDebug, "keep-debug", "auto", "Keep the step debugger: auto (if xdebug.mode has debug), yes, no")
	for _, c := range []*cobra.Command{setupCmd, teardownCmd} {
		c.Flags().BoolVar(&flagSetupNoUp, "no-up", false, "Write or remove the overlay files without running docker compose up")
	}
	rootCmd.AddCommand(setupCmd)
	rootCmd.AddCommand(teardownCmd)
}

func composeArgs(files []string, rest ...string) []string {
	args := []string{"compose"}
	for _, f := range files {
		args = append(args, "-f", f)
	}
	return append(args, rest...)
}

func runSetup(cmd *cobra.Command, args []string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	proof, proofErr := overlay.TakeProof(root)
	if proofErr != nil {
		fmt.Fprintf(os.Stderr, "⚠ %v — the no-change proof will be skipped\n", proofErr)
	}

	files := overlay.DetectComposeFiles(root, os.Getenv("COMPOSE_FILE"))
	if len(files) == 0 {
		return fmt.Errorf("no compose file in %s: legacy-map setup targets Docker Compose projects (for a local PHP, see legacy-map init)", root)
	}
	stateDir, err := overlay.StateDirFor(root)
	if err != nil {
		return err
	}

	service := flagSetupService
	if service == "" {
		out, err := dockerOutput(root, composeArgs(files, "ps", "--services")...)
		if err == nil {
			service = pickPHPService(out)
		}
		if service == "" {
			return fmt.Errorf("could not detect the PHP service (is the stack up?): use --service=NAME")
		}
	}

	scanDir := "/usr/local/etc/php/conf.d"
	if out, err := dockerOutput(root, composeArgs(files, "exec", "-T", service, "php", "--ini")...); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if v, ok := strings.CutPrefix(line, "Scan for additional .ini files in:"); ok {
				if scanDir, err = overlay.ResolveScanDir(v); err != nil {
					return fmt.Errorf("service %s: %w (nothing written, service not recreated)", service, err)
				}
			}
		}
	}

	mode, startWith := "", ""
	if out, err := dockerOutput(root, composeArgs(files, "exec", "-T", service, "php", "-r", `echo (getenv("XDEBUG_MODE") ?: ini_get("xdebug.mode")), "|", ini_get("xdebug.start_with_request");`)...); err == nil {
		mode, startWith, _ = strings.Cut(strings.TrimSpace(out), "|")
	}
	keepDebug := strings.Contains(mode, "debug")
	switch flagSetupKeepDebug {
	case "yes":
		keepDebug = true
	case "no":
		keepDebug = false
	}
	debugSession := ""
	if keepDebug && (startsWithEveryRequest(startWith) || flagSetupKeepDebug == "yes") {
		debugSession = "PHPSTORM"
	}

	traceDir := flagSetupTraceDir
	if traceDir == "" {
		traceDir = filepath.Join(stateDir, "traces")
	}
	if traceDir, err = filepath.Abs(traceDir); err != nil {
		return err
	}

	plan := overlay.Plan{
		ProjectRoot: root, StateDir: stateDir, TraceDir: traceDir, ContainerTraceDir: flagSetupContainerTraceDir,
		Service: service, ScanDir: scanDir, ComposeFiles: files, KeepDebug: keepDebug, DebugSession: debugSession,
	}
	override := filepath.Join(stateDir, overlay.OverrideName)
	st := overlay.State{
		ProjectRoot: root, Service: service, ComposeFiles: files, Override: override,
		INI: filepath.Join(stateDir, overlay.ININame), TraceDir: traceDir, ContainerTraceDir: flagSetupContainerTraceDir,
		CreatedAt: time.Now(),
	}
	if proofErr == nil {
		st.Proof = &proof
	}
	stage, err := overlay.Stage(plan, st)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	checked := append(append([]string(nil), files...), filepath.Join(stage, overlay.OverrideName))
	if out, err := dockerExec(root, composeArgs(checked, "config", "-q")...); err != nil {
		return fmt.Errorf("docker compose config rejects the overlay (nothing written to %s, %s not recreated): %v\n%s", stateDir, service, err, strings.TrimSpace(out))
	}
	if err := overlay.Commit(stage, plan); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "✓ Overlay accepted by docker compose config and written to %s (xdebug.ini, compose.override.yaml)\n", stateDir)
	fmt.Fprintf(os.Stderr, "  service %s, ini loaded from %s/zz-legacy-map.ini, traces %s → %s\n", service, scanDir, flagSetupContainerTraceDir, traceDir)
	if keepDebug {
		fmt.Fprintf(os.Stderr, "  step debugger kept (xdebug.mode=debug,trace%s)\n", map[bool]string{true: ", XDEBUG_SESSION set: debug stays on for every request", false: ""}[debugSession != ""])
	}

	allFiles := append(append([]string(nil), files...), override)
	if !flagSetupNoUp {
		out, err := dockerExec(root, composeArgs(allFiles, "up", "-d", service)...)
		if err != nil {
			return fmt.Errorf("docker compose up failed: %v\n%s", err, out)
		}
		fmt.Fprintf(os.Stderr, "✓ %s recreated with the overlay\n", service)
	}

	if proofErr == nil {
		if after, err := overlay.TakeProof(root); err == nil && after == proof {
			fmt.Fprintln(os.Stderr, "✓ Project unchanged: git status and git diff are byte-identical to before setup")
		} else {
			fmt.Fprintln(os.Stderr, "⚠ git status or git diff changed during setup")
		}
	}
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Keep the overlay in your shell for later docker compose commands:")
	fmt.Fprintf(os.Stderr, "  export COMPOSE_FILE=%s\n", strings.Join(allFiles, string(os.PathListSeparator)))
	fmt.Fprintln(os.Stderr, "Serve the traces to Claude Code:")
	fmt.Fprintf(os.Stderr, "  legacy-map setup-mcp %s\n", traceDir)
	fmt.Fprintln(os.Stderr, "Undo:")
	fmt.Fprintln(os.Stderr, "  legacy-map teardown")
	return nil
}

func startsWithEveryRequest(value string) bool {
	return value == "yes" || value == "1"
}

func runTeardown(cmd *cobra.Command, args []string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	stateDir, err := overlay.StateDirFor(root)
	if err != nil {
		return err
	}
	st, err := overlay.ReadState(stateDir)
	if err != nil {
		return fmt.Errorf("no legacy-map setup found for %s (%v)", root, err)
	}
	if !flagSetupNoUp {
		out, err := dockerExec(root, composeArgs(st.ComposeFiles, "up", "-d", st.Service)...)
		if err != nil {
			return fmt.Errorf("docker compose up failed: %v\n%s", err, out)
		}
		fmt.Fprintf(os.Stderr, "✓ %s recreated without the overlay\n", st.Service)
	}
	if err := overlay.RemoveFiles(stateDir); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "✓ Overlay removed from %s (traces kept in %s)\n", stateDir, st.TraceDir)
	if st.Proof != nil {
		after, err := overlay.TakeProof(root)
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "⚠ cannot check the project: %v\n", err)
		case after == *st.Proof:
			fmt.Fprintln(os.Stderr, "✓ Project byte-identical to before setup (git status and git diff sha256 unchanged)")
		default:
			fmt.Fprintln(os.Stderr, "⚠ The project changed since setup (git status or git diff differ): not caused by legacy-map, which writes outside the project")
		}
	}
	return nil
}
