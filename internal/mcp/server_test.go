package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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
