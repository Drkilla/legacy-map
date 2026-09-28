package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/drkilla/legacy-map/internal/calltree"
	"github.com/drkilla/legacy-map/internal/watcher"
	"github.com/mark3labs/mcp-go/mcp"
)

func callTool(t *testing.T, h func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), ctx context.Context, args map[string]any) string {
	t.Helper()
	res, err := h(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(mcp.TextContent); ok {
			text += tc.Text
		}
	}
	return text
}

func TestTriggerTrace_DoesNotSendUselessHeaderTrigger(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	callTool(t, handleTriggerTrace(watcher.NewStore(5), 5), ctx, map[string]any{"url": srv.URL + "/ping"})

	if got == nil {
		t.Fatal("request not received")
	}
	if v := got.Header.Get("X-Xdebug-Trigger"); v != "" {
		t.Fatalf("X-Xdebug-Trigger is not an XDebug trigger and must not be sent, got %q", v)
	}
	if got.URL.Query().Get("XDEBUG_TRACE") == "" {
		t.Fatal("expected XDEBUG_TRACE query trigger")
	}
	if c, err := got.Cookie("XDEBUG_TRACE"); err != nil || c.Value == "" {
		t.Fatal("expected XDEBUG_TRACE cookie trigger")
	}
}

func fixtureTrace(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "simple.xt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func startWatcher(t *testing.T, dir string) *watcher.Watcher {
	t.Helper()
	w := watcher.New(watcher.Config{Dir: dir, BufferSize: 10, PathPrefix: "/var/www/app/"})
	go w.Run()
	t.Cleanup(w.Stop)
	time.Sleep(200 * time.Millisecond)
	return w
}

func TestTriggerTrace_ReturnsTheTraceOfItsOwnRequest(t *testing.T) {
	dir := t.TempDir()
	w := startWatcher(t, dir)
	trace := fixtureTrace(t)

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		name := "trace.2947952957._cart_7_items_2_XDEBUG_TRACE=" + r.URL.Query().Get("XDEBUG_TRACE") + ".1790587807.000001.xt"
		if err := os.WriteFile(filepath.Join(dir, name), trace, 0644); err != nil {
			t.Errorf("write trace: %v", err)
		}
		time.Sleep(1500 * time.Millisecond)
		decoy := filepath.Join(dir, "trace.2947952957._ping_background=1.1790587808.692504.xt")
		if err := os.WriteFile(decoy, trace, 0644); err != nil {
			t.Errorf("write decoy: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()

	out := callTool(t, handleTriggerTrace(w.Store(), 5), context.Background(), map[string]any{"url": srv.URL + "/cart/7/items/2", "method": "DELETE"})

	var res struct {
		RunID string `json:"run_id"`
		Trace struct {
			TraceFile string `json:"trace_file"`
			RunID     string `json:"run_id"`
			URI       string `json:"uri"`
		} `json:"trace"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("expected a JSON trace result, got: %s", out)
	}
	if strings.Contains(res.Trace.TraceFile, "background") {
		t.Fatalf("trigger_trace returned the concurrent request's trace: %s", res.Trace.TraceFile)
	}
	if res.RunID == "" || res.Trace.RunID != res.RunID {
		t.Fatalf("expected the trace of run %q, got run %q (%s)", res.RunID, res.Trace.RunID, res.Trace.TraceFile)
	}
	if res.Trace.URI != "/cart/7/items/2" {
		t.Fatalf("uri = %q", res.Trace.URI)
	}
}

func TestTriggerTrace_FailureNamesWatchedDirAndRunID(t *testing.T) {
	dir := t.TempDir()
	w := startWatcher(t, dir)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out := callTool(t, handleTriggerTrace(w.Store(), 5), ctx, map[string]any{"url": srv.URL + "/ping"})

	if !strings.Contains(out, dir) {
		t.Fatalf("failure message should name the watched directory %s, got:\n%s", dir, out)
	}
	if !regexp.MustCompile(`lm-[0-9a-f]{16}`).MatchString(out) {
		t.Fatalf("failure message should give the run id, got:\n%s", out)
	}
	if !strings.Contains(out, "%R") {
		t.Fatalf("failure message should mention the %%R requirement, got:\n%s", out)
	}
}

func TestGetLastTrace_ByRunID(t *testing.T) {
	store := watcher.NewStore(5)
	store.Add(&calltree.TraceResult{TraceFile: "a.xt", RunID: "lm-00000000000000aa"})
	store.Add(&calltree.TraceResult{TraceFile: "b.xt"})

	out := callTool(t, handleGetLastTrace(store), context.Background(), map[string]any{"run_id": "lm-00000000000000aa"})
	if !strings.Contains(out, `"trace_file":"a.xt"`) || strings.Contains(out, `"trace_file":"b.xt"`) {
		t.Fatalf("expected only the trace of the run, got %s", out)
	}

	out = callTool(t, handleGetLastTrace(store), context.Background(), map[string]any{"run_id": "lm-00000000000000bb"})
	if !strings.Contains(out, "lm-00000000000000bb") {
		t.Fatalf("expected a message naming the missing run, got %s", out)
	}
}

func TestListTraces_ShowsIngestionInProgress(t *testing.T) {
	dir := t.TempDir()
	w := startWatcher(t, dir)
	lines := strings.Split(string(fixtureTrace(t)), "\n")
	os.WriteFile(filepath.Join(dir, "trace.1._big_XDEBUG_TRACE=lm-00000000000000cc.1790500000.000001.xt"), []byte(strings.Join(lines[:6], "\n")+"\n"), 0644)
	time.Sleep(700 * time.Millisecond)

	out := callTool(t, handleListTraces(w.Store()), context.Background(), map[string]any{})
	if !strings.Contains(out, `"status":"ingesting"`) || !strings.Contains(out, "lm-00000000000000cc") {
		t.Fatalf("list_traces should show the trace being ingested, got: %s", out)
	}
}

func TestTriggerTrace_KeepsWaitingWhileItsTraceIsBeingIngested(t *testing.T) {
	dir := t.TempDir()
	w := startWatcher(t, dir)
	lines := strings.Split(strings.TrimRight(string(fixtureTrace(t)), "\n"), "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		name := filepath.Join(dir, "trace.1._slow_XDEBUG_TRACE="+r.URL.Query().Get("XDEBUG_TRACE")+".1790500000.000001.xt")
		go func() {
			f, err := os.Create(name)
			if err != nil {
				return
			}
			defer f.Close()
			for _, l := range lines {
				f.WriteString(l + "\n")
				time.Sleep(2 * time.Second / time.Duration(len(lines)))
			}
		}()
	}))
	defer srv.Close()

	h := handleTriggerTraceWith(w.Store(), triggerConfig{defaultTimeout: 5, traceWait: 700 * time.Millisecond, ingestWait: 10 * time.Second})
	out := callTool(t, h, context.Background(), map[string]any{"url": srv.URL + "/slow"})
	if !strings.Contains(out, `"run_id":"lm-`) || !strings.Contains(out, `"call_tree"`) {
		t.Fatalf("expected the trace once its ingestion finished, got: %s", out)
	}
}

func TestGetLastTrace_EmptyStoreMentionsIngestionInProgress(t *testing.T) {
	store := watcher.NewStore(5)
	store.SetPending(watcher.PendingIngest{Path: "/traces/trace.1._big.1.2.xt", Size: 580 << 20, State: "writing"})
	out := callTool(t, handleGetLastTrace(store), context.Background(), map[string]any{})
	if !strings.Contains(out, "trace.1._big.1.2.xt") || !strings.Contains(out, "writing") {
		t.Fatalf("expected the pending ingestion to be reported, got: %s", out)
	}
}

func TestTriggerTrace_FocusIsAppliedToItsRun(t *testing.T) {
	dir := t.TempDir()
	w := watcher.New(watcher.Config{Dir: dir, BufferSize: 10, PathPrefix: "/app/"})
	go w.Run()
	t.Cleanup(w.Stop)
	time.Sleep(200 * time.Millisecond)
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "vendor-sandwich.xt"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		os.WriteFile(filepath.Join(dir, "trace.1._cart_XDEBUG_TRACE="+r.URL.Query().Get("XDEBUG_TRACE")+".1790500000.000001.xt"), data, 0644)
	}))
	defer srv.Close()

	out := callTool(t, handleTriggerTrace(w.Store(), 5), context.Background(), map[string]any{
		"url":   srv.URL + "/cart/7/items/2",
		"focus": `Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor::process`,
	})
	if !strings.Contains(out, `"focus":true`) || !strings.Contains(out, `"class":"Sylius\\Component\\Core\\OrderProcessing\\OrderPaymentProcessor","method":"process"`) {
		t.Fatalf("expected the focused vendor method in the returned trace, got: %s", out)
	}
}

func fakePHPWritingTrace(t *testing.T, fixture string) {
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
cp "` + abs + `" "$dir/$name.xt"
echo "1 test, 4 assertions"
exit 1
`
	os.WriteFile(filepath.Join(bin, "php"), []byte(script), 0755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestTraceCommand_TracesAPHPScript(t *testing.T) {
	dir := t.TempDir()
	w := watcher.New(watcher.Config{Dir: dir, BufferSize: 10, PathPrefix: "/app/"})
	go w.Run()
	t.Cleanup(w.Stop)
	time.Sleep(200 * time.Millisecond)
	fakePHPWritingTrace(t, filepath.Join("..", "..", "testdata", "vendor-sandwich.xt"))

	h := handleTraceCommand(w.Store(), commandConfig{hostTraceDir: dir, timeout: 30 * time.Second})
	out := callTool(t, h, context.Background(), map[string]any{
		"php_args": []any{"bin/console", "app:cart:recalculate", "7"},
		"focus":    `Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor::process`,
	})
	var res struct {
		RunID    string `json:"run_id"`
		ExitCode int    `json:"exit_code"`
		Output   string `json:"output_tail"`
		Trace    struct {
			RunID    string `json:"run_id"`
			CallTree any    `json:"call_tree"`
		} `json:"trace"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("expected a JSON result, got: %s", out)
	}
	if res.RunID == "" || res.Trace.RunID != res.RunID || res.Trace.CallTree == nil {
		t.Fatalf("expected the trace of the run, got: %s", out)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "4 assertions") {
		t.Fatalf("expected exit code and output tail, got: %s", out)
	}
	if !strings.Contains(out, `"focus":true`) {
		t.Fatalf("focus should apply to the command run: %s", out)
	}
}

func TestTraceCommand_OnlyRunsPHPScriptsOfTheProject(t *testing.T) {
	h := handleTraceCommand(watcher.NewStore(5), commandConfig{hostTraceDir: t.TempDir(), timeout: time.Second})
	for _, args := range []map[string]any{
		{"php_args": []any{"-r", "system('id');"}},
		{"php_args": []any{"-d", "auto_prepend_file=/etc/passwd", "x.php"}},
		{"php_args": []any{"../../outside.php"}},
		{"php_args": []any{"/usr/local/bin/anything.php"}},
		{"php_args": []any{"bin/console"}, "compose_service": "php; rm -rf /"},
	} {
		out := callTool(t, h, context.Background(), args)
		if !strings.Contains(out, "refused") {
			t.Errorf("expected %v to be refused, got: %s", args, out)
		}
	}
}

func TestTraceCommand_FiltersPHPUnitInternals(t *testing.T) {
	dir := t.TempDir()
	w := watcher.New(watcher.Config{Dir: dir, BufferSize: 10, PathPrefix: "/app/"})
	go w.Run()
	t.Cleanup(w.Stop)
	time.Sleep(200 * time.Millisecond)
	fakePHPWritingTrace(t, filepath.Join("..", "..", "testdata", "phpunit-kernel-browser.xt"))

	out := callTool(t, handleTraceCommand(w.Store(), commandConfig{hostTraceDir: dir, timeout: 30 * time.Second}), context.Background(), map[string]any{
		"php_args": []any{"vendor/bin/phpunit", "--filter", "DeleteOrderItemFromCartTest"},
	})
	var res struct {
		Trace struct {
			CallTree *calltree.CallNode `json:"call_tree"`
		} `json:"trace"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Trace.CallTree == nil {
		t.Fatalf("expected a trace, got: %s", out)
	}
	var visit func(n *calltree.CallNode)
	var phpunitNodes []string
	visit = func(n *calltree.CallNode) {
		if strings.HasPrefix(n.FunctionName, `PHPUnit\`) && !n.External {
			phpunitNodes = append(phpunitNodes, n.FunctionName)
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(res.Trace.CallTree)
	if len(phpunitNodes) > 0 {
		t.Fatalf("PHPUnit internals should be filtered for a phpunit run, got %v", phpunitNodes)
	}
	if len(res.Trace.CallTree.Children) == 0 || !strings.HasPrefix(res.Trace.CallTree.Children[0].FunctionName, `App\Tests\`) {
		t.Fatalf("the test method should be the first node under {main}, got %+v", res.Trace.CallTree.Children)
	}
}

func TestTriggerTrace_WarmsUpWithAnUntracedRequestFirst(t *testing.T) {
	type seen struct {
		method string
		traced bool
	}
	var requests []seen
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		_, cookieErr := r.Cookie("XDEBUG_TRACE")
		requests = append(requests, seen{r.Method, r.URL.Query().Get("XDEBUG_TRACE") != "" || cookieErr == nil})
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	callTool(t, handleTriggerTrace(watcher.NewStore(5), 5), ctx, map[string]any{"url": srv.URL + "/cart/7/items/2", "method": "DELETE"})

	if len(requests) != 2 || requests[0].traced || requests[0].method != http.MethodHead || !requests[1].traced || requests[1].method != http.MethodDelete {
		t.Fatalf("expected an untraced HEAD warm-up then the traced DELETE, got %+v", requests)
	}

	requests = nil
	ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel2()
	callTool(t, handleTriggerTrace(watcher.NewStore(5), 5), ctx2, map[string]any{"url": srv.URL + "/ping", "warmup": false})
	if len(requests) != 1 {
		t.Fatalf("warmup=false should send the traced request only, got %+v", requests)
	}
}

func TestOutputsHideIdentifiersFromTraceFileNames(t *testing.T) {
	const leak = "04A1B2C3D4E5F6"
	store := watcher.NewStore(5)
	store.SetPending(watcher.PendingIngest{Path: "/traces/trace.1._api_badges_RFID-04A1B2C3D4E5F6_scan_XDEBUG_TRACE=lm-0123456789abcdef.1790500000.000001.xt", RunID: "lm-0123456789abcdef", Size: 1 << 20, State: "writing"})

	outputs := map[string]string{
		"list_traces":           callTool(t, handleListTraces(store), context.Background(), map[string]any{}),
		"get_last_trace":        callTool(t, handleGetLastTrace(store), context.Background(), map[string]any{}),
		"trigger_trace failure": traceNotFoundMessage(store, "GET", "http://127.0.0.1:8081/api/badges/RFID-04A1B2C3D4E5F6/scan?token=abc123", "lm-0123456789abcdef", 200, false, 30, 15*time.Second, 0),
	}
	for name, out := range outputs {
		if strings.Contains(out, leak) || strings.Contains(out, "abc123") {
			t.Errorf("%s leaks an identifier from a URI or a trace file name:\n%s", name, out)
		}
		if !strings.Contains(out, "lm-0123456789abcdef") {
			t.Errorf("%s should still name the run id:\n%s", name, out)
		}
	}
}
