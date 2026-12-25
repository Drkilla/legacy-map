package watcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDetectURIFromFilename(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"trace.2947952957._ping_XDEBUG_TRACE=1.1790587016.457616.xt", "/ping"},
		{"trace.2947952957._ping_background=1.1790587806.692504.xt", "/ping?background=1"},
		{"trace.2947952957._catalog_prices_XDEBUG_TRACE=1_lines=1900000.1790588866.510589.xt", "/catalog/prices?lines=1900000"},
		{"trace.2947952957._cart_7_items_2_XDEBUG_TRACE=1.1790587016.483119.xt", "/cart/7/items/2"},
		{"trace.2947952957._admin_constants_list-update.1790500300.000005.xt", "/admin/constants/list-update"},
		{"trace.1790588139._ping_XDEBUG_TRACE=1.xt", "/ping"},
		{"/some/dir/trace.1234._api_login.1790500300.000005.xt.gz", "/api/login"},
		{"trace.4013607337..1790588707.645144.xt", ""},
		{"trace.2947952957.index_php.1790588730.127420.xt", ""},
		{"trace.4013607337.xt", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			method, uri := DetectURIFromFilename(c.name)
			if method != "" {
				t.Errorf("method = %q, want empty", method)
			}
			if uri != c.want {
				t.Errorf("uri = %q, want %q", uri, c.want)
			}
		})
	}
}

func TestRunIDFromFilename(t *testing.T) {
	cases := map[string]string{
		"trace.2947952957._cart_7_items_2_XDEBUG_TRACE=lm-3f2a9c7e5b1d0a44.1790587016.483119.xt": "lm-3f2a9c7e5b1d0a44",
		"trace.2947952957._ping_XDEBUG_TRACE=1.1790587016.457616.xt":                             "",
		"trace.2947952957._ping_background=1.1790587806.692504.xt":                               "",
		"lm-run.lm-00ff00ff00ff00ff.xt.gz":                                                       "lm-00ff00ff00ff00ff",
	}
	for name, want := range cases {
		if got := RunIDFromFilename(name); got != want {
			t.Errorf("RunIDFromFilename(%q) = %q, want %q", name, got, want)
		}
	}
}

func fixtureLines(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "simple.xt"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func withTraceStart(lines []string, start string) []string {
	out := append([]string(nil), lines...)
	out[2] = "TRACE START [" + start + "]"
	return out
}

func runWatcher(t *testing.T, cfg Config) *Watcher {
	t.Helper()
	w := New(cfg)
	go w.Run()
	t.Cleanup(w.Stop)
	return w
}

func waitFor(t *testing.T, d time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

func TestWatcher_IngestsTraceWrittenForLongerThanTenSeconds(t *testing.T) {
	dir := t.TempDir()
	w := runWatcher(t, Config{Dir: dir, BufferSize: 5})
	time.Sleep(200 * time.Millisecond)

	lines := fixtureLines(t)
	path := filepath.Join(dir, "trace.1._slow.1790500000.000001.xt")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	body := lines[:len(lines)-1]
	for _, l := range body {
		fmt.Fprintln(f, l)
		time.Sleep(11500 * time.Millisecond / time.Duration(len(body)))
	}
	fmt.Fprintln(f, lines[len(lines)-1])
	f.Close()

	if !waitFor(t, 5*time.Second, func() bool { return w.Store().Count() == 1 }) {
		t.Fatal("a trace written for more than 10 s was never ingested")
	}
	if got := w.Store().Last(1)[0].TotalCalls; got != 10 {
		t.Fatalf("expected the complete trace (10 calls), got %d", got)
	}
}

func TestWatcher_ReingestsAFileRewrittenUnderTheSameName(t *testing.T) {
	dir := t.TempDir()
	w := runWatcher(t, Config{Dir: dir, BufferSize: 5})
	time.Sleep(200 * time.Millisecond)

	lines := fixtureLines(t)
	path := filepath.Join(dir, "trace.4013607337.xt")
	os.WriteFile(path, []byte(strings.Join(withTraceStart(lines, "2026-09-28 09:38:10.000000"), "\n")+"\n"), 0644)
	if !waitFor(t, 5*time.Second, func() bool { return w.Store().Count() == 1 }) {
		t.Fatal("first run not ingested")
	}
	time.Sleep(700 * time.Millisecond)
	os.WriteFile(path, []byte(strings.Join(withTraceStart(lines, "2026-09-28 09:38:20.000000"), "\n")+"\n"), 0644)

	if !waitFor(t, 5*time.Second, func() bool { return len(w.Store().All()) == 2 }) {
		t.Fatalf("second run written under the same name was not ingested: %d trace(s) in store", len(w.Store().All()))
	}
}

func TestWatcher_StartupOrderFollowsModificationTime(t *testing.T) {
	dir := t.TempDir()
	lines := []byte(strings.Join(fixtureLines(t), "\n") + "\n")
	now := time.Now()
	names := []string{
		"trace.1._zz_old_report.1790500300.000005.xt",
		"trace.1._admin_constants_list-update.1790500400.000001.xt",
		"trace.1._checkout.1790599999.999999.xt",
	}
	ages := []time.Duration{48 * time.Hour, 2 * time.Hour, time.Minute}
	for i, n := range names {
		p := filepath.Join(dir, n)
		os.WriteFile(p, lines, 0644)
		ts := now.Add(-ages[i])
		os.Chtimes(p, ts, ts)
	}

	w := runWatcher(t, Config{Dir: dir, BufferSize: 5})
	if !waitFor(t, 5*time.Second, func() bool { return w.Store().Count() == 3 }) {
		t.Fatal("existing traces not ingested")
	}
	last := w.Store().Last(3)
	got := []string{last[0].URI, last[1].URI, last[2].URI}
	want := []string{"/checkout", "/admin/constants/list-update", "/zz/old/report"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("newest-first order should follow mtime: got %v, want %v", got, want)
		}
	}
}

func TestWatcher_ReportsIngestionInProgress(t *testing.T) {
	dir := t.TempDir()
	w := runWatcher(t, Config{Dir: dir, BufferSize: 5})
	time.Sleep(200 * time.Millisecond)

	lines := fixtureLines(t)
	path := filepath.Join(dir, "trace.1._big.1790500000.000001.xt")
	os.WriteFile(path, []byte(strings.Join(lines[:6], "\n")+"\n"), 0644)

	if !waitFor(t, 3*time.Second, func() bool { return len(w.Store().Pending()) == 1 }) {
		t.Fatal("a trace being written should be reported as pending")
	}
	p := w.Store().Pending()[0]
	if filepath.Base(p.Path) != filepath.Base(path) || p.Size == 0 {
		t.Fatalf("unexpected pending entry %+v", p)
	}
}

func copySecretsFixture(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "secrets.xt"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func grepDir(t *testing.T, dir string, needles []string) []string {
	t.Helper()
	var found []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		data, _ := os.ReadFile(p)
		for _, n := range needles {
			if strings.Contains(string(data), n) {
				found = append(found, fmt.Sprintf("%s in %s", n, p))
			}
		}
		return nil
	})
	return found
}

func TestWatcher_DeletesRawTraceAndKeepsOnlyTheMaskedArtifact(t *testing.T) {
	dir := t.TempDir()
	w := runWatcher(t, Config{Dir: dir, BufferSize: 5, PathPrefix: "/app/"})
	time.Sleep(200 * time.Millisecond)
	raw := copySecretsFixture(t, dir, "trace.1._api_badges_scan_token=abc123.1790500000.000001.xt")

	if !waitFor(t, 5*time.Second, func() bool { return w.Store().Count() == 1 }) {
		t.Fatal("trace not ingested")
	}
	if !waitFor(t, 2*time.Second, func() bool { _, err := os.Stat(raw); return os.IsNotExist(err) }) {
		t.Fatal("raw trace should be deleted after ingestion")
	}
	if leaks := grepDir(t, dir, []string{"04A1B2C3D4E5F6", "sk_live_", "e2e-fixture-not-a-secret", "pa55w0rd", "abc123"}); len(leaks) > 0 {
		t.Fatalf("secrets left on disk: %v", leaks)
	}
	artifacts, _ := filepath.Glob(filepath.Join(dir, ".legacy-map", "artifacts", "*.json"))
	if len(artifacts) != 1 {
		t.Fatalf("expected one masked artifact, got %v", artifacts)
	}
	if uri := w.Store().Last(1)[0].URI; strings.Contains(uri, "abc123") {
		t.Fatalf("query values must be masked in the uri, got %q", uri)
	}
}

func TestWatcher_KeepRaw(t *testing.T) {
	dir := t.TempDir()
	w := runWatcher(t, Config{Dir: dir, BufferSize: 5, KeepRaw: true})
	time.Sleep(200 * time.Millisecond)
	raw := copySecretsFixture(t, dir, "trace.1._api_badges_scan.1790500000.000001.xt")
	if !waitFor(t, 5*time.Second, func() bool { return w.Store().Count() == 1 }) {
		t.Fatal("trace not ingested")
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(raw); err != nil {
		t.Fatalf("--keep-raw should keep the raw trace: %v", err)
	}
}

func TestWatcher_ReloadsMaskedArtifactsAfterRestart(t *testing.T) {
	dir := t.TempDir()
	first := New(Config{Dir: dir, BufferSize: 5})
	go first.Run()
	time.Sleep(200 * time.Millisecond)
	copySecretsFixture(t, dir, "trace.1._api_badges_scan.1790500000.000001.xt")
	if !waitFor(t, 5*time.Second, func() bool { return first.Store().Count() == 1 }) {
		t.Fatal("trace not ingested")
	}
	time.Sleep(300 * time.Millisecond)
	first.Stop()

	second := runWatcher(t, Config{Dir: dir, BufferSize: 5})
	if !waitFor(t, 3*time.Second, func() bool { return len(second.Store().All()) == 1 }) {
		t.Fatal("masked artifact not reloaded after restart")
	}
	if uri := second.Store().Last(1)[0].URI; uri != "/api/badges/scan" {
		t.Fatalf("reloaded trace uri = %q", uri)
	}
}

func TestWatcher_UnreadableTraceStaysReportedAsFailed(t *testing.T) {
	dir := t.TempDir()
	w := runWatcher(t, Config{Dir: dir, BufferSize: 5})
	time.Sleep(200 * time.Millisecond)

	lines := fixtureLines(t)
	broken := append(append([]string(nil), lines[:3]...), "garbage", lines[len(lines)-1])
	os.WriteFile(filepath.Join(dir, "trace.1._broken.1790500000.000002.xt"), []byte(strings.Join(broken, "\n")+"\n"), 0644)

	time.Sleep(2 * time.Second)
	pending := w.Store().Pending()
	if len(pending) != 1 || pending[0].State != "failed" || pending[0].Error == "" {
		t.Fatalf("an unreadable trace should stay reported as failed with its error, got %+v", pending)
	}
}

func TestMaskedName(t *testing.T) {
	cases := map[string]string{
		"/traces/trace.1._api_badges_RFID-04A1B2C3D4E5F6_scan_XDEBUG_TRACE=lm-0123456789abcdef.1790500000.000001.xt": "trace.1._api_badges_RFID-[REDACTED]_scan.1790500000.000001.xt",
		"trace.1._catalog_prices_lines=1900000_token=abc123.1790500000.000001.xt":                                    "trace.1._catalog_prices_lines=1900000_token=[masked].1790500000.000001.xt",
		"trace.1._big.1.2.xt":                            "trace.1._big.1.2.xt",
		"trace.4013607337.xt":                            "trace.4013607337.xt",
		"/a/.legacy-map/artifacts/0123456789abcdef.json": "0123456789abcdef.json",
	}
	for in, want := range cases {
		if got := MaskedName(in); got != want {
			t.Errorf("MaskedName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWatcher_TraceNamesAndErrorsHideURIIdentifiers(t *testing.T) {
	dir := t.TempDir()
	w := runWatcher(t, Config{Dir: dir, BufferSize: 5, StallTimeout: 500 * time.Millisecond})
	time.Sleep(200 * time.Millisecond)

	lines := fixtureLines(t)
	os.WriteFile(filepath.Join(dir, "trace.1._api_badges_RFID-04A1B2C3D4E5F6_scan.1790500000.000001.xt"), []byte(strings.Join(lines[:len(lines)-1], "\n")+"\n"), 0644)
	broken := append(append([]string(nil), lines[:3]...), "garbage", lines[len(lines)-1])
	os.WriteFile(filepath.Join(dir, "trace.1._api_badges_RFID-9F8E7D6C5B4A39_scan.1790500000.000002.xt"), []byte(strings.Join(broken, "\n")+"\n"), 0644)

	failed := func() *PendingIngest {
		for _, p := range w.Store().Pending() {
			if p.State == "failed" {
				return &p
			}
		}
		return nil
	}
	if !waitFor(t, 5*time.Second, func() bool { return w.Store().Count() == 1 && failed() != nil }) {
		t.Fatalf("expected one partial snapshot and one failed ingestion, got %d trace(s), pending %+v", w.Store().Count(), w.Store().Pending())
	}
	r := w.Store().Last(1)[0]
	if !r.Incomplete {
		t.Fatalf("expected a partial snapshot, got %+v", r)
	}
	if strings.Contains(r.TraceFile, "04A1B2C3D4E5F6") || strings.Contains(r.URI, "04A1B2C3D4E5F6") {
		t.Errorf("partial snapshot leaks the identifier of its URI: trace_file=%q uri=%q", r.TraceFile, r.URI)
	}
	if e := failed().Error; e == "" || strings.Contains(e, "9F8E7D6C5B4A39") {
		t.Errorf("failed ingestion error should be reported without the identifier of its URI, got %q", e)
	}
}
