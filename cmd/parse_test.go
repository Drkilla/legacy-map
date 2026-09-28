package cmd

import (
	"io"
	"os"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	f()
	w.Close()
	os.Stdout = orig
	return <-done
}

func TestParse_FocusFlag(t *testing.T) {
	out := captureStdout(t, func() {
		rootCmd.SetArgs([]string{"parse", "--format=tree", "--app-ns=App\\", "--path-prefix=/app/",
			"--focus=Sylius\\Component\\Core\\OrderProcessing\\OrderPaymentProcessor::process", "../testdata/vendor-sandwich.xt"})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("parse: %v", err)
		}
	})
	if !strings.Contains(out, `Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor->process`) || !strings.Contains(out, "[focus]") {
		t.Fatalf("expected the focused vendor method in the tree, got:\n%s", out)
	}
}
