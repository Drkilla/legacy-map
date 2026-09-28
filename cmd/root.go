package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/drkilla/legacy-map/internal/calltree"
	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/format"
	mcpserver "github.com/drkilla/legacy-map/internal/mcp"
	"github.com/drkilla/legacy-map/internal/redact"
	"github.com/drkilla/legacy-map/internal/watcher"
	"github.com/mark3labs/mcp-go/server"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "legacy-map",
	Short: "XDebug trace analyzer for PHP/Symfony applications",
}

var parseCmd = &cobra.Command{
	Use:   "parse <file.xt|file.xt.gz>",
	Short: "Parse an XDebug trace file (raw or gzipped) and output the filtered call tree as JSON",
	Args:  cobra.ExactArgs(1),
	RunE:  runParse,
}

var watchCmd = &cobra.Command{
	Use:   "watch <directory>",
	Short: "Watch a directory for new .xt/.xt.gz files and parse them automatically",
	Args:  cobra.ExactArgs(1),
	RunE:  runWatch,
}

var serveCmd = &cobra.Command{
	Use:   "serve <directory>",
	Short: "Watch a directory and expose traces via MCP server (stdio)",
	Args:  cobra.ExactArgs(1),
	RunE:  runServe,
}

var (
	flagExcludeNS   []string
	flagAppNS       []string
	flagPathPrefix  string
	flagScenario    string
	flagBufferSize  int
	flagHTTPTimeout int
	flagPretty      bool
	flagReturns     string
	flagNoCollapse  bool
	flagPreset      []string
	flagFormat      string
	flagIngestWait  int
	flagStall       int
	flagFocus       []string
	flagReveal      bool
	flagKeepRaw     bool
)

func init() {
	// Shared flags for all commands that use filtering
	for _, cmd := range []*cobra.Command{parseCmd, watchCmd, serveCmd, runCmd, ingestCmd} {
		cmd.Flags().StringSliceVar(&flagExcludeNS, "exclude-ns", nil,
			"Additional namespaces to exclude (comma-separated, e.g. Sentry\\,Jean85\\)")
		cmd.Flags().StringSliceVar(&flagAppNS, "app-ns", nil,
			"Application namespace prefixes (default: App\\)")
		cmd.Flags().StringVar(&flagPathPrefix, "path-prefix", "/app/",
			"Path prefix to strip from filenames to make them relative")
		cmd.Flags().StringVar(&flagReturns, "returns", "value",
			"Return value mode: value (default, masked: numbers and booleans shown, other values reduced to their type), type (type only), none (omit)")
		cmd.Flags().BoolVar(&flagReveal, "reveal", false,
			"Show strings inside --focus subtrees (known secret shapes stay redacted)")
		cmd.Flags().BoolVar(&flagNoCollapse, "no-collapse", false,
			"Disable collapsing of trivial leaf calls (getters, setters, hydrations)")
		cmd.Flags().StringSliceVar(&flagPreset, "preset", nil,
			"Framework presets adding excluded namespaces, comma-separated (symfony, laravel, phpunit)")
		cmd.Flags().StringSliceVar(&flagFocus, "focus", nil,
			"Function prefixes to expand fully with their values, vendor code included (e.g. Vendor\\Class::method)")
	}

	parseCmd.Flags().StringVar(&flagScenario, "scenario", "",
		"Optional scenario label (e.g. 'Login flow')")
	for _, cmd := range []*cobra.Command{parseCmd, runCmd, ingestCmd} {
		cmd.Flags().BoolVar(&flagPretty, "pretty", false,
			"Pretty-print JSON output (default: compact)")
		cmd.Flags().StringVar(&flagFormat, "format", "json",
			"Output format: json (default), tree, mermaid, markdown")
	}

	for _, cmd := range []*cobra.Command{watchCmd, serveCmd, runCmd, ingestCmd} {
		cmd.Flags().BoolVar(&flagKeepRaw, "keep-raw", false,
			"Keep the raw .xt file after ingestion (default: deleted, only the masked artifact is kept)")
	}
	for _, cmd := range []*cobra.Command{watchCmd, serveCmd} {
		cmd.Flags().IntVar(&flagBufferSize, "buffer-size", 20,
			"Number of recent traces to keep in memory")
		cmd.Flags().IntVar(&flagStall, "stall-timeout", 10,
			"Seconds without growth after which a trace with no TRACE END is ingested as a partial snapshot")
	}

	serveCmd.Flags().IntVar(&flagHTTPTimeout, "http-timeout", 30,
		"Default HTTP timeout in seconds for trigger_trace MCP tool")
	serveCmd.Flags().StringVar(&flagComposeService, "compose-service", "",
		"Docker Compose service used by the trace_command MCP tool (default: local php)")
	serveCmd.Flags().StringVar(&flagContainerTraceDir, "container-trace-dir", "/tmp/xdebug-traces",
		"Trace directory inside the container, mounted on the served directory (trace_command)")
	serveCmd.Flags().IntVar(&flagIngestWait, "ingest-wait", 300,
		"Seconds trigger_trace keeps waiting while the trace of its run is still being written or parsed")

	rootCmd.AddCommand(parseCmd)
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(ingestCmd)
	rootCmd.AddCommand(watchCmd)
	rootCmd.AddCommand(serveCmd)
}

// SetVersion sets the version string displayed by --version.
func SetVersion(v string) {
	rootCmd.Version = v
}

// Execute runs the root command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		var code exitCodeError
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		os.Exit(1)
	}
}

type exitCodeError int

func (e exitCodeError) Error() string {
	return fmt.Sprintf("traced command exited with status %d", int(e))
}

func parseTraceFile(path string, cfg *filter.Config, opts *calltree.BuildOptions) (*calltree.TraceResult, error) {
	result, err := calltree.ParseTraceFile(path, cfg, flagPathPrefix, opts)
	if err != nil {
		return nil, err
	}
	result.Timestamp = time.Now().Format(time.RFC3339)
	var uri string
	result.HTTPMethod, uri = watcher.DetectURIFromFilename(path)
	result.URI = redact.URI(uri)
	result.RunID = watcher.RunIDFromFilename(path)
	return result, nil
}

func runParse(cmd *cobra.Command, args []string) error {
	path := args[0]
	if flagReveal && len(flagFocus) == 0 {
		return fmt.Errorf("--reveal shows strings inside focused calls only: add --focus=<Class::method>")
	}
	cfg, err := buildFilterConfig()
	if err != nil {
		return err
	}

	start := time.Now()
	result, err := parseTraceFile(path, cfg, buildOptions())
	if err != nil {
		return err
	}
	result.Scenario = flagScenario
	parseDur := time.Since(start)

	fmt.Fprintf(os.Stderr, "✓ Parsed %s in %s\n", path, parseDur.Round(time.Millisecond))
	return printResult(result)
}

func printResult(result *calltree.TraceResult) error {
	fmt.Fprintf(os.Stderr, "  Raw calls:      %d\n", result.TotalCalls)
	fmt.Fprintf(os.Stderr, "  Tree nodes:     %d\n", result.FilteredCalls)
	fmt.Fprintf(os.Stderr, "  Duration:       %.1f ms\n", result.DurationMs)
	fmt.Fprintf(os.Stderr, "  Services:       %d\n", len(result.ServicesUsed))
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "  ⚠ %s\n", w)
	}

	if flagFormat != "json" {
		out, err := format.Render(result, flagFormat)
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	}

	enc := json.NewEncoder(os.Stdout)
	if flagPretty {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(result)
}

func buildOptions() *calltree.BuildOptions {
	mode := flagReturns
	if mode == "truncate" {
		mode = "value"
	}
	return &calltree.BuildOptions{
		ReturnsMode: mode,
		Collapse:    !flagNoCollapse,
		Reveal:      flagReveal,
	}
}

// validateTraceDir ensures the watched directory exists before starting.
func validateTraceDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("trace directory %s: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("trace directory %s is not a directory", dir)
	}
	return nil
}

func runWatch(cmd *cobra.Command, args []string) error {
	dir := args[0]
	if err := validateTraceDir(dir); err != nil {
		return err
	}
	cfg, err := buildFilterConfig()
	if err != nil {
		return err
	}

	w := watcher.New(watcher.Config{
		Dir:          dir,
		BufferSize:   flagBufferSize,
		Filter:       cfg,
		PathPrefix:   flagPathPrefix,
		BuildOptions: buildOptions(),
		StallTimeout: time.Duration(flagStall) * time.Second,
		KeepRaw:      flagKeepRaw,
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Fprintf(os.Stderr, "\n🛑 Stopping watcher...\n")
		w.Stop()
	}()

	return w.Run()
}

func runServe(cmd *cobra.Command, args []string) error {
	dir := args[0]
	if err := validateTraceDir(dir); err != nil {
		return err
	}
	cfg, err := buildFilterConfig()
	if err != nil {
		return err
	}

	serveOpts := buildOptions()

	w := watcher.New(watcher.Config{
		Dir:          dir,
		BufferSize:   flagBufferSize,
		Filter:       cfg,
		PathPrefix:   flagPathPrefix,
		BuildOptions: serveOpts,
		StallTimeout: time.Duration(flagStall) * time.Second,
		KeepRaw:      flagKeepRaw,
	})

	log.SetOutput(os.Stderr) // Keep log output on stderr, stdio is for MCP

	// Start watcher in background — a watcher failure must be visible,
	// otherwise the MCP server keeps running without ever capturing traces
	go func() {
		if err := w.Run(); err != nil {
			log.Printf("✗ Watcher stopped: %v — traces will no longer be captured", err)
		}
	}()

	// Create and start MCP server on stdio
	mcpSrv := mcpserver.NewServer(w.Store(), mcpserver.Options{
		HTTPTimeout:       flagHTTPTimeout,
		Version:           rootCmd.Version,
		IngestWait:        time.Duration(flagIngestWait) * time.Second,
		TraceDir:          dir,
		ComposeService:    flagComposeService,
		ContainerTraceDir: flagContainerTraceDir,
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("🛑 Stopping...")
		w.Stop()
	}()

	// ServeStdio blocks until stdin is closed or error
	if err := server.ServeStdio(mcpSrv); err != nil {
		w.Stop()
		return fmt.Errorf("MCP server: %w", err)
	}

	w.Stop()
	return nil
}

func buildFilterConfig() (*filter.Config, error) {
	return buildFilterConfigWith(flagPreset)
}

func buildFilterConfigWith(presets []string) (*filter.Config, error) {
	excluded := make([]string, 0, len(filter.DefaultExcludedNamespaces)+len(flagExcludeNS))
	excluded = append(excluded, filter.DefaultExcludedNamespaces...)

	presetExtra, err := filter.PresetExcludes(strings.Join(presets, ","))
	if err != nil {
		return nil, err
	}
	excluded = append(excluded, presetExtra...)
	excluded = append(excluded, flagExcludeNS...)

	appPrefixes := flagAppNS
	if len(appPrefixes) == 0 {
		if detected := filter.DetectComposerAppNamespaces("."); len(detected) > 0 {
			appPrefixes = detected
			fmt.Fprintf(os.Stderr, "✓ App namespaces from composer.json: %s\n", strings.Join(detected, ", "))
		} else {
			appPrefixes = filter.DefaultAppPrefixes
		}
	}

	return filter.NewConfig(excluded, appPrefixes).WithFocus(flagFocus), nil
}
