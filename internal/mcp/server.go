package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/drkilla/legacy-map/internal/calltree"
	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/redact"
	"github.com/drkilla/legacy-map/internal/runner"
	"github.com/drkilla/legacy-map/internal/watcher"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// NewServer creates an MCP server wired to the given trace store.
// httpTimeout is the default HTTP timeout for trigger_trace (in seconds).
// version is the legacy-map binary version reported to MCP clients.
type Options struct {
	HTTPTimeout       int
	Version           string
	IngestWait        time.Duration
	TraceDir          string
	ComposeService    string
	ContainerTraceDir string
	WorkDir           string
	CommandTimeout    time.Duration
}

func NewServer(store *watcher.Store, opts Options) *server.MCPServer {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.IngestWait <= 0 {
		opts.IngestWait = 5 * time.Minute
	}
	s := server.NewMCPServer("legacy-map", opts.Version)

	s.AddTool(toolGetLastTrace(), handleGetLastTrace(store))
	s.AddTool(toolGetTraceByURI(), handleGetTraceByURI(store))
	s.AddTool(toolListTraces(), handleListTraces(store))
	s.AddTool(toolTriggerTrace(), handleTriggerTraceWith(store, triggerConfig{
		defaultTimeout: opts.HTTPTimeout,
		traceWait:      15 * time.Second,
		ingestWait:     opts.IngestWait,
	}))
	s.AddTool(toolTraceCommand(), handleTraceCommand(store, commandConfig{
		hostTraceDir:      opts.TraceDir,
		containerTraceDir: opts.ContainerTraceDir,
		composeService:    opts.ComposeService,
		workDir:           opts.WorkDir,
		timeout:           opts.CommandTimeout,
		ingestWait:        opts.IngestWait,
	}))

	return s
}

// --- Tool definitions ---

func toolGetLastTrace() mcp.Tool {
	return mcp.Tool{
		Name: "get_last_trace",
		Description: `Get the full call tree of the N most recent XDebug traces. Each trace shows the complete filtered execution flow: which controllers, services, repositories, and entities were called, in what order, with parameters and return values.

Use this after trigger_trace or to review recently captured traces.`,
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
			Properties: map[string]any{
				"n": map[string]any{
					"type":        "integer",
					"description": "Number of traces to return (default: 1, max: 20)",
					"default":     1,
				},
				"run_id": map[string]any{
					"type":        "string",
					"description": "Return only the trace of this run (run_id given by trigger_trace)",
				},
			},
		},
	}
}

func toolGetTraceByURI() mcp.Tool {
	return mcp.Tool{
		Name: "get_trace_by_uri",
		Description: `Find traces matching a specific URI pattern. Use this to retrieve traces for a specific endpoint without triggering a new request.

Example: get_trace_by_uri("/clients") returns all traces whose URI contains "/clients".`,
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
			Properties: map[string]any{
				"uri": map[string]any{
					"type":        "string",
					"description": "URI fragment to search for",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "Maximum number of traces to return (default: 1)",
					"default":     1,
				},
			},
			Required: []string{"uri"},
		},
	}
}

func toolListTraces() mcp.Tool {
	return mcp.Tool{
		Name: "list_traces",
		Description: `List all XDebug traces currently in memory with metadata (URI, HTTP method, duration, call counts).

USE THIS TOOL FIRST when the user asks about application flows, endpoint behavior, or wants to understand what the app does. Check if relevant traces already exist before triggering new ones.`,
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
		},
	}
}

func toolTriggerTrace() mcp.Tool {
	return mcp.Tool{
		Name: "trigger_trace",
		Description: `Trace a real HTTP request through the PHP/Symfony application using XDebug runtime capture.

USE THIS TOOL whenever the user asks:
- "what happens when I call/POST/GET [endpoint]"
- "trace the flow of [endpoint]"
- "retrace moi ce qui se passe sur [endpoint]"
- "show me the execution path of [request]"
- "qu'est-ce qui se passe quand [action]"
- any question about runtime behavior, execution flow, or what code is actually called

This gives the REAL execution flow captured at runtime, not static code analysis.
Values are masked: numbers, booleans and null are shown, strings, arrays and objects are reduced to their type (string(12), array(3), object(App\Entity\Order)); strings are shown only inside a focus when the server runs with --reveal, and known secret shapes are redacted even then.
Each call gets a run id sent as the XDEBUG_TRACE trigger value; the returned trace is the one whose file name carries that id, never a trace of another request (xdebug.trace_output_name must contain %R).
The result is filtered to show only application code (App\ namespace), with framework internals collapsed.

Parameters:
- url: Full URL to call (e.g. http://localhost:8000/api/clients)
- method: HTTP method (default: GET)
- body: Request body for POST/PUT/PATCH
- headers: Additional headers (e.g. Authorization Bearer token)
- timeout: HTTP timeout in seconds (default: 30)`,
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
			Properties: map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "Full URL to call (e.g. http://localhost:8000/api/clients)",
				},
				"method": map[string]any{
					"type":        "string",
					"description": "HTTP method (default: GET)",
					"default":     "GET",
				},
				"body": map[string]any{
					"type":        "string",
					"description": "Request body for POST/PUT/PATCH",
				},
				"headers": map[string]any{
					"type":        "object",
					"description": `Additional HTTP headers (e.g. {"Authorization": "Bearer xxx", "Content-Type": "application/json"})`,
					"additionalProperties": map[string]any{
						"type": "string",
					},
				},
				"timeout": map[string]any{
					"type":        "integer",
					"description": "HTTP timeout in seconds (default: 30). Increase for slow endpoints (LLM calls, heavy processing).",
				},
				"focus": map[string]any{
					"type":        "string",
					"description": `Comma-separated function prefixes to expand fully, vendor code included (e.g. "Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor::process"). The focused call and everything it calls are kept with parameters and return values.`,
				},
			},
			Required: []string{"url"},
		},
	}
}

func toolTraceCommand() mcp.Tool {
	return mcp.Tool{
		Name: "trace_command",
		Description: `Run a PHP script of the project with XDebug tracing (a PHPUnit test, a Symfony console command, a messenger consumer…) and return its filtered call tree.

Use it when the behaviour to explain only happens outside HTTP: a functional test with the kernel browser, a command, a worker.
Only PHP scripts relative to the project are accepted (php_args[0] is the script, e.g. "vendor/bin/phpunit" or "bin/console"); php options such as -r or -d are refused.
The trace is correlated to the run through a run id, values are masked like trigger_trace, and PHPUnit internals are filtered out.`,
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
			Properties: map[string]any{
				"php_args": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": `Arguments given to php, script first: ["vendor/bin/phpunit", "--filter", "DeleteOrderItemFromCartTest"]`,
				},
				"compose_service": map[string]any{
					"type":        "string",
					"description": "Docker Compose service to run the command in (default: the one given to legacy-map serve --compose-service, or the local php)",
				},
				"focus": map[string]any{
					"type":        "string",
					"description": "Comma-separated function prefixes to expand fully, vendor code included",
				},
				"timeout": map[string]any{
					"type":        "integer",
					"description": "Seconds before the command is killed (default: 300)",
				},
				"warmup": map[string]any{
					"type":        "boolean",
					"description": "Run bin/console cache:warmup (untraced, in the env of the command) first (default: true)",
				},
			},
			Required: []string{"php_args"},
		},
	}
}

// --- Handlers ---

func handleGetLastTrace(store *watcher.Store) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if runID := req.GetString("run_id", ""); runID != "" {
			if t := store.FindRun(runID); t != nil {
				return jsonResult([]*calltree.TraceResult{t})
			}
			return textResult(fmt.Sprintf("No trace for run %s in memory yet. Traces of large requests can take a while to be written and parsed: call list_traces to see what is available.", runID)), nil
		}

		n := req.GetInt("n", 1)
		if n < 1 {
			n = 1
		}
		if n > 20 {
			n = 20
		}

		traces := store.Last(n)
		if len(traces) == 0 {
			if pending := store.Pending(); len(pending) > 0 {
				return textResult("No trace ready yet. " + describePending(pending)), nil
			}
			return textResult("No traces available. Trigger a request with ?XDEBUG_TRACE=1 or use trigger_trace to capture one."), nil
		}

		return jsonResult(traces)
	}
}

func handleGetTraceByURI(store *watcher.Store) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		uri, err := req.RequireString("uri")
		if err != nil {
			return nil, err
		}
		limit := req.GetInt("limit", 1)
		if limit < 1 {
			limit = 1
		}

		all := store.All()
		var matches []*calltree.TraceResult
		for _, t := range all {
			if strings.Contains(t.URI, uri) {
				matches = append(matches, t)
			}
		}

		if len(matches) == 0 {
			return textResult("No traces found matching URI '" + uri + "'."), nil
		}

		totalMatches := len(matches)
		if limit < totalMatches {
			matches = matches[:limit]
		}

		type searchResult struct {
			Traces       []*calltree.TraceResult `json:"traces"`
			TotalMatches int                     `json:"total_matches"`
			Returned     int                     `json:"returned"`
			Note         string                  `json:"note,omitempty"`
		}

		result := searchResult{
			Traces:       matches,
			TotalMatches: totalMatches,
			Returned:     len(matches),
		}
		if totalMatches > limit {
			result.Note = fmt.Sprintf("%d other traces match this URI. Use limit=%d to see all.", totalMatches-limit, totalMatches)
		}

		return jsonResult(result)
	}
}

func handleListTraces(store *watcher.Store) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		all := store.All()
		pending := store.Pending()
		if len(all) == 0 && len(pending) == 0 {
			return textResult("No traces available."), nil
		}

		type traceSummary struct {
			Status        string  `json:"status"`
			RunID         string  `json:"run_id,omitempty"`
			Timestamp     string  `json:"timestamp"`
			HTTPMethod    string  `json:"http_method,omitempty"`
			URI           string  `json:"uri,omitempty"`
			TotalCallsRaw int     `json:"total_calls_raw"`
			FilteredCalls int     `json:"total_calls_filtered"`
			DurationMs    float64 `json:"duration_ms"`
			TraceFile     string  `json:"trace_file"`
		}
		type pendingSummary struct {
			Status    string `json:"status"`
			RunID     string `json:"run_id,omitempty"`
			State     string `json:"state"`
			SizeBytes int64  `json:"size_bytes"`
			SinceSec  int    `json:"since_s"`
			Error     string `json:"error,omitempty"`
			TraceFile string `json:"trace_file"`
		}

		summaries := make([]any, 0, len(all)+len(pending))
		for _, p := range pending {
			status := "ingesting"
			if p.State == "failed" {
				status = "failed"
			}
			summaries = append(summaries, pendingSummary{
				Status:    status,
				RunID:     p.RunID,
				State:     p.State,
				SizeBytes: p.Size,
				SinceSec:  int(time.Since(p.Since).Seconds()),
				Error:     p.Error,
				TraceFile: watcher.MaskedPath(p.Path),
			})
		}
		for _, t := range all {
			status := "ready"
			if t.Incomplete {
				status = "incomplete"
			}
			summaries = append(summaries, traceSummary{
				Status:        status,
				RunID:         t.RunID,
				Timestamp:     t.Timestamp,
				HTTPMethod:    t.HTTPMethod,
				URI:           t.URI,
				TotalCallsRaw: t.TotalCalls,
				FilteredCalls: t.FilteredCalls,
				DurationMs:    t.DurationMs,
				TraceFile:     t.TraceFile,
			})
		}

		return jsonResult(summaries)
	}
}

func describePending(pending []watcher.PendingIngest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d trace file(s) being ingested:", len(pending))
	for _, p := range pending {
		fmt.Fprintf(&b, "\n  - %s (%.1f MB, %s for %ds", watcher.MaskedName(p.Path), float64(p.Size)/(1<<20), p.State, int(time.Since(p.Since).Seconds()))
		if p.RunID != "" {
			fmt.Fprintf(&b, ", run %s", p.RunID)
		}
		if p.Error != "" {
			fmt.Fprintf(&b, ": %s", p.Error)
		}
		b.WriteString(")")
	}
	return b.String()
}

type triggerConfig struct {
	defaultTimeout int
	traceWait      time.Duration
	ingestWait     time.Duration
}

func handleTriggerTrace(store *watcher.Store, defaultTimeout int) server.ToolHandlerFunc {
	return handleTriggerTraceWith(store, triggerConfig{defaultTimeout: defaultTimeout, traceWait: 15 * time.Second, ingestWait: 5 * time.Minute})
}

func handleTriggerTraceWith(store *watcher.Store, cfg triggerConfig) server.ToolHandlerFunc {
	defaultTimeout := cfg.defaultTimeout
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		rawURL, err := req.RequireString("url")
		if err != nil {
			return nil, err
		}

		method := strings.ToUpper(req.GetString("method", "GET"))
		body := req.GetString("body", "")

		timeout := req.GetInt("timeout", defaultTimeout)
		if timeout < 1 {
			timeout = defaultTimeout
		}

		u, err := url.Parse(rawURL)
		if err != nil {
			return textResult(fmt.Sprintf("Invalid URL: %s", err)), nil
		}
		requestURI := u.RequestURI()
		runID := watcher.NewRunID()
		q := u.Query()
		q.Set("XDEBUG_TRACE", runID)
		u.RawQuery = q.Encode()

		if focus := req.GetString("focus", ""); focus != "" {
			store.SetRunOptions(runID, watcher.RunOptions{Focus: strings.Split(focus, ",")})
		}

		countBefore := store.Count()

		userHeaders := map[string]string{}
		if args := req.GetArguments(); args != nil {
			if headersMap, ok := args["headers"].(map[string]any); ok {
				for k, v := range headersMap {
					if vs, ok := v.(string); ok {
						userHeaders[k] = vs
					}
				}
			}
		}
		client := &http.Client{Timeout: time.Duration(timeout) * time.Second}

		if req.GetBool("warmup", true) {
			if warm, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil); err == nil {
				for k, v := range userHeaders {
					warm.Header.Set(k, v)
				}
				if resp, err := client.Do(warm); err == nil {
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			}
		}

		var bodyReader io.Reader
		if body != "" {
			bodyReader = strings.NewReader(body)
		}
		httpReq, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
		if err != nil {
			return textResult(fmt.Sprintf("Request creation error: %s", err)), nil
		}
		httpReq.AddCookie(&http.Cookie{Name: "XDEBUG_TRACE", Value: runID})
		httpReq.Header.Set("X-Legacy-Map-Run", runID)
		for k, v := range userHeaders {
			httpReq.Header.Set(k, v)
		}

		resp, err := client.Do(httpReq)

		httpTimedOut := false
		statusCode := 0
		if err != nil {
			if !isTimeoutError(err) {
				var urlErr *url.Error
				if errors.As(err, &urlErr) {
					err = urlErr.Err
				}
				return textResult(fmt.Sprintf("HTTP error on %s %s (run %s): %s", method, maskURL(rawURL), runID, err)), nil
			}
			httpTimedOut = true
		} else {
			statusCode = resp.StatusCode
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}

		waitDuration := cfg.traceWait
		waitCtx, cancel := context.WithTimeout(ctx, waitDuration)
		defer cancel()

		trace, ok := store.WaitForRun(waitCtx, runID)
		if !ok && ctx.Err() == nil {
			if _, pending := store.PendingRun(runID); pending {
				ingestCtx, cancelIngest := context.WithTimeout(ctx, cfg.ingestWait)
				defer cancelIngest()
				trace, ok = store.WaitForRun(ingestCtx, runID)
				waitDuration += cfg.ingestWait
			}
		}
		if !ok {
			return textResult(traceNotFoundMessage(store, method, rawURL, runID, statusCode, httpTimedOut, timeout, waitDuration, countBefore)), nil
		}

		trace.HTTPMethod = method
		trace.URI = redact.URI(requestURI)

		type triggerResult struct {
			HTTPStatus int                   `json:"http_status"`
			Request    string                `json:"request"`
			RunID      string                `json:"run_id"`
			Warning    string                `json:"warning,omitempty"`
			Trace      *calltree.TraceResult `json:"trace"`
		}
		result := triggerResult{
			HTTPStatus: statusCode,
			Request:    fmt.Sprintf("%s %s://%s%s", method, u.Scheme, u.Host, redact.URI(requestURI)),
			RunID:      runID,
			Trace:      trace,
		}
		if httpTimedOut {
			result.Warning = fmt.Sprintf("HTTP request timed out after %ds, but the trace of run %s was captured.", timeout, runID)
		}
		return jsonResult(result)
	}
}

func maskURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "(unparsable URL)"
	}
	return fmt.Sprintf("%s://%s%s", u.Scheme, u.Host, redact.URI(u.RequestURI()))
}

func traceNotFoundMessage(store *watcher.Store, method, rawURL, runID string, statusCode int, httpTimedOut bool, timeout int, waited time.Duration, countBefore int) string {
	var b strings.Builder
	shownURL := maskURL(rawURL)
	dir := store.SourceDir()
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if httpTimedOut {
		fmt.Fprintf(&b, "HTTP request %s %s timed out after %ds", method, shownURL, timeout)
	} else {
		fmt.Fprintf(&b, "Request %s %s returned status %d", method, shownURL, statusCode)
	}
	fmt.Fprintf(&b, ", but no trace for run %s appeared in %s within %ds.\n\n", runID, dir, int(waited.Seconds()))

	others := store.AddedSince(countBefore)
	if len(others) == 0 {
		b.WriteString("No trace at all was ingested from this directory meanwhile.\n\n")
	} else {
		fmt.Fprintf(&b, "%d other trace(s) were ingested meanwhile, none carrying this run id:\n", len(others))
		for i, t := range others {
			if i == 5 {
				fmt.Fprintf(&b, "  … %d more\n", len(others)-5)
				break
			}
			label := watcher.MaskedName(t.TraceFile)
			if t.URI != "" {
				label = t.URI + " (" + label + ")"
			}
			if t.RunID != "" {
				label += ", run " + t.RunID
			}
			fmt.Fprintf(&b, "  - %s\n", label)
		}
		b.WriteString("\n")
	}

	b.WriteString("Likely causes:\n")
	fmt.Fprintf(&b, "  1. The PHP process writes its traces elsewhere: another compose stack or worktree, or a volume that does not map xdebug.output_dir to %s. A stack with its own trace directory needs its own `legacy-map serve <that directory>`.\n", dir)
	b.WriteString("  2. XDebug did not trace this request: xdebug.mode must include trace and xdebug.start_with_request must be trigger or yes. In FrankenPHP worker mode, per-request triggers are ignored.\n")
	b.WriteString("  3. The trace file name does not carry the run id: the id travels in the query string, so xdebug.trace_output_name must contain %R (e.g. trace.%c.%R.%u).\n")
	if p, pending := store.PendingRun(runID); pending {
		fmt.Fprintf(&b, "  4. The trace of this run is still being ingested (%s, %s, %.1f MB): fetch it later with get_last_trace run_id=%s.\n", watcher.MaskedName(p.Path), p.State, float64(p.Size)/(1<<20), runID)
	} else {
		b.WriteString("  4. The trace is large and still being written or parsed: check list_traces again in a moment.\n")
	}
	if httpTimedOut {
		fmt.Fprintf(&b, "  5. The HTTP call was cut after %ds: retry with timeout=%d or start the server with --http-timeout=%d.\n", timeout, timeout*2, timeout*2)
	}
	return b.String()
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// --- Helpers ---

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			mcp.TextContent{Type: "text", Text: text},
		},
	}
}

func jsonResult(v any) (*mcp.CallToolResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			mcp.TextContent{Type: "text", Text: string(b)},
		},
	}, nil
}

type commandConfig struct {
	hostTraceDir      string
	containerTraceDir string
	composeService    string
	workDir           string
	timeout           time.Duration
	traceWait         time.Duration
	ingestWait        time.Duration
}

var composeServiceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func validatePHPArgs(args []string) error {
	if len(args) == 0 || args[0] == "" {
		return errors.New("refused: php_args must start with a PHP script of the project")
	}
	first := args[0]
	if strings.HasPrefix(first, "-") {
		return fmt.Errorf("refused: php options (%s) are not allowed, php_args must start with a script path", first)
	}
	if filepath.IsAbs(first) {
		return fmt.Errorf("refused: %s is absolute, the script must be relative to the project", first)
	}
	if clean := filepath.Clean(first); clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("refused: %s is outside the project", first)
	}
	return nil
}

func handleTraceCommand(store *watcher.Store, cfg commandConfig) server.ToolHandlerFunc {
	if cfg.timeout <= 0 {
		cfg.timeout = 5 * time.Minute
	}
	if cfg.traceWait <= 0 {
		cfg.traceWait = 15 * time.Second
	}
	if cfg.ingestWait <= 0 {
		cfg.ingestWait = 5 * time.Minute
	}
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var phpArgs []string
		if raw, ok := req.GetArguments()["php_args"].([]any); ok {
			for _, a := range raw {
				if s, ok := a.(string); ok {
					phpArgs = append(phpArgs, s)
				}
			}
		}
		if err := validatePHPArgs(phpArgs); err != nil {
			return textResult(err.Error()), nil
		}
		service := req.GetString("compose_service", cfg.composeService)
		if service != "" && !composeServiceName.MatchString(service) {
			return textResult(fmt.Sprintf("refused: %q is not a compose service name", service)), nil
		}
		hostDir, err := filepath.Abs(cfg.hostTraceDir)
		if err != nil {
			return textResult(fmt.Sprintf("trace directory: %s", err)), nil
		}

		runID := watcher.NewRunID()
		var runOpts watcher.RunOptions
		if focus := req.GetString("focus", ""); focus != "" {
			runOpts.Focus = strings.Split(focus, ",")
		}
		if isPHPUnit(phpArgs) {
			runOpts.Excludes, _ = filter.PresetExcludes("phpunit")
		}
		store.SetRunOptions(runID, runOpts)

		workDir := cfg.workDir
		if workDir == "" {
			workDir, _ = os.Getwd()
		}
		if req.GetBool("warmup", true) {
			if argv := runner.SymfonyWarmup(workDir, phpArgs); len(argv) > 0 {
				warmCtx, cancelWarm := context.WithTimeout(ctx, cfg.timeout)
				wc := runner.Plain(warmCtx, service, argv)
				wc.Dir = workDir
				wc.Run()
				cancelWarm()
			}
		}

		timeout := cfg.timeout
		if s := req.GetInt("timeout", 0); s > 0 {
			timeout = time.Duration(s) * time.Second
		}
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		c, err := runner.BuildContext(runCtx, runner.Spec{
			Argv:              append([]string{"php"}, phpArgs...),
			ComposeService:    service,
			HostTraceDir:      hostDir,
			ContainerTraceDir: cfg.containerTraceDir,
			RunID:             runID,
		})
		if err != nil {
			return textResult(err.Error()), nil
		}
		if cfg.workDir != "" {
			c.Dir = cfg.workDir
		}
		var output bytes.Buffer
		c.Stdout = &output
		c.Stderr = &output

		exitCode := 0
		if err := c.Run(); err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				return textResult(fmt.Sprintf("run %s: cannot start %s: %s", runID, c.Args[0], err)), nil
			}
			exitCode = exitErr.ExitCode()
		}

		waitCtx, cancelWait := context.WithTimeout(ctx, cfg.traceWait)
		defer cancelWait()
		trace, ok := store.WaitForRun(waitCtx, runID)
		if !ok && ctx.Err() == nil {
			if _, pending := store.PendingRun(runID); pending {
				ingestCtx, cancelIngest := context.WithTimeout(ctx, cfg.ingestWait)
				defer cancelIngest()
				trace, ok = store.WaitForRun(ingestCtx, runID)
			}
		}
		tail := redact.Text(lastLines(output.String(), 20))
		if !ok {
			where := "the local php"
			if service != "" {
				where = fmt.Sprintf("service %q (with %s mounted on %s)", service, cfg.containerTraceDir, hostDir)
			}
			return textResult(fmt.Sprintf("run %s exited with status %d but no trace %s.xt was ingested from %s.\nXDebug must be loaded by %s (php -m | grep -i xdebug); run legacy-map doctor for a full diagnosis.\n\nOutput tail:\n%s",
				runID, exitCode, runner.TraceName(runID), hostDir, where, tail)), nil
		}

		type commandResult struct {
			RunID      string                `json:"run_id"`
			Command    string                `json:"command"`
			ExitCode   int                   `json:"exit_code"`
			OutputTail string                `json:"output_tail"`
			Trace      *calltree.TraceResult `json:"trace"`
		}
		return jsonResult(commandResult{
			RunID:      runID,
			Command:    "php " + strings.Join(phpArgs, " "),
			ExitCode:   exitCode,
			OutputTail: tail,
			Trace:      trace,
		})
	}
}

func isPHPUnit(args []string) bool {
	for _, a := range args {
		if strings.Contains(filepath.Base(a), "phpunit") {
			return true
		}
	}
	return false
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
