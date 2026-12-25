package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/drkilla/legacy-map/internal/doctor"
	"github.com/drkilla/legacy-map/internal/overlay"
	"github.com/drkilla/legacy-map/internal/watcher"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Explain why tracing does not work here and what to change",
	Long: `Checks the PHP environment that produces the traces: XDebug loaded, trace mode
(XDEBUG_MODE overrides included), computerized format, return values, XDebug 2
settings silently ignored, trigger mode, FrankenPHP worker, whether the directory
XDebug writes to is the one legacy-map reads, and whether the Symfony cache is cold.
Uses the service and trace directory of legacy-map setup when there is one.`,
	Args:         cobra.NoArgs,
	RunE:         runDoctor,
	SilenceUsage: true,
}

var (
	flagDoctorService  string
	flagDoctorTraceDir string
	flagDoctorJSON     bool
)

func init() {
	doctorCmd.Flags().StringVar(&flagDoctorService, "compose-service", "", "Docker Compose service running PHP (default: the one of legacy-map setup, else the local php)")
	doctorCmd.Flags().StringVar(&flagDoctorTraceDir, "trace-dir", "", "Host directory legacy-map reads the traces from (default: the one of legacy-map setup, else ./xdebug-traces)")
	doctorCmd.Flags().BoolVar(&flagDoctorJSON, "json", false, "Print the facts and checks as JSON")
	rootCmd.AddCommand(doctorCmd)
}

func runDoctor(cmd *cobra.Command, args []string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	service, traceDir := flagDoctorService, flagDoctorTraceDir
	if stateDir, err := overlay.StateDirFor(root); err == nil {
		if st, err := overlay.ReadState(stateDir); err == nil {
			if service == "" {
				service = st.Service
			}
			if traceDir == "" {
				traceDir = st.TraceDir
			}
		}
	}
	if traceDir == "" {
		if _, err := os.Stat("xdebug-traces"); err == nil {
			traceDir = "xdebug-traces"
		}
	}

	var out string
	if service != "" {
		out, err = dockerExec(root, "compose", "exec", "-T", service, "php", "-r", doctor.FactsScript)
	} else {
		var b []byte
		b, err = exec.Command("php", "-r", doctor.FactsScript).CombinedOutput()
		out = string(b)
	}
	facts, parseErr := doctor.ParseFacts(out)
	if parseErr != nil {
		where := "the local php"
		if service != "" {
			where = "service " + service
		}
		return fmt.Errorf("cannot run php in %s: %v (%v)", where, parseErr, err)
	}

	if traceDir != "" && facts.OutputDir != "" {
		abs, _ := filepath.Abs(traceDir)
		facts.HostTraceDir = abs
		visible := probeTraceDir(root, service, facts.OutputDir, abs)
		facts.ProbeVisible = &visible
	}

	checks := doctor.Evaluate(facts)
	if flagDoctorJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"facts": facts, "checks": checks}); err != nil {
			return err
		}
	} else {
		icons := map[string]string{doctor.StatusOK: "✓", doctor.StatusWarn: "⚠", doctor.StatusFail: "✗"}
		for _, c := range checks {
			fmt.Printf("%s %s: %s\n", icons[c.Status], c.Name, c.Detail)
			if c.Fix != "" && c.Status != doctor.StatusOK {
				fmt.Printf("    → %s\n", c.Fix)
			}
		}
	}
	if doctor.Failed(checks) {
		return errors.New("doctor found blocking problems")
	}
	return nil
}

func probeTraceDir(root, service, outputDir, hostDir string) bool {
	name := ".legacy-map-probe-" + watcher.NewRunID()
	inContainer := filepath.Join(outputDir, name)
	onHost := filepath.Join(hostDir, name)
	defer os.Remove(onHost)
	if service != "" {
		if _, err := dockerExec(root, "compose", "exec", "-T", service, "touch", inContainer); err != nil {
			return false
		}
		defer dockerExec(root, "compose", "exec", "-T", service, "rm", "-f", inContainer)
	} else {
		if err := os.WriteFile(inContainer, nil, 0o644); err != nil {
			return false
		}
		defer os.Remove(inContainer)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(onHost); err == nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}
