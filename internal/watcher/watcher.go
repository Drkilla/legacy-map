package watcher

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/drkilla/legacy-map/internal/calltree"
	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/parser"
	"github.com/drkilla/legacy-map/internal/redact"
	"github.com/fsnotify/fsnotify"
)

type Config struct {
	Dir                 string
	BufferSize          int
	Filter              *filter.Config
	PathPrefix          string
	BuildOptions        *calltree.BuildOptions
	StallTimeout        time.Duration
	GzipSettle          time.Duration
	PollInterval        time.Duration
	MaxConcurrentParses int
	KeepRaw             bool
}

type fileState struct {
	running bool
	dirty   bool
	size    int64
	modTime time.Time
	failure PendingIngest
}

type Watcher struct {
	cfg      Config
	store    *Store
	done     chan struct{}
	stopOnce sync.Once
	mu       sync.Mutex
	files    map[string]*fileState
	parseSem chan struct{}
}

func New(cfg Config) *Watcher {
	if cfg.BufferSize <= 0 {
		cfg.BufferSize = 20
	}
	if cfg.Filter == nil {
		cfg.Filter = filter.NewDefaultConfig()
	}
	if cfg.StallTimeout <= 0 {
		cfg.StallTimeout = 10 * time.Second
	}
	if cfg.GzipSettle <= 0 {
		cfg.GzipSettle = 2 * time.Second
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 200 * time.Millisecond
	}
	if cfg.MaxConcurrentParses <= 0 {
		cfg.MaxConcurrentParses = 2
	}
	store := NewStore(cfg.BufferSize)
	store.sourceDir = cfg.Dir
	return &Watcher{
		cfg:      cfg,
		store:    store,
		done:     make(chan struct{}),
		files:    map[string]*fileState{},
		parseSem: make(chan struct{}, cfg.MaxConcurrentParses),
	}
}

func (w *Watcher) Store() *Store {
	return w.store
}

func (w *Watcher) Run() error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer fsw.Close()

	if err := fsw.Add(w.cfg.Dir); err != nil {
		return fmt.Errorf("watch dir %s: %w", w.cfg.Dir, err)
	}

	log.Printf("👀 Watching %s for .xt/.xt.gz files (buffer: %d)", w.cfg.Dir, w.cfg.BufferSize)

	w.loadArtifacts()
	go w.processExisting()

	for {
		select {
		case event, ok := <-fsw.Events:
			if !ok {
				return nil
			}
			if isTraceFile(event.Name) && (event.Has(fsnotify.Create) || event.Has(fsnotify.Write)) {
				w.schedule(event.Name)
			}
		case err, ok := <-fsw.Errors:
			if !ok {
				return nil
			}
			log.Printf("⚠ Watch error: %v", err)
		case <-w.done:
			return nil
		}
	}
}

func (w *Watcher) Stop() {
	w.stopOnce.Do(func() {
		close(w.done)
	})
}

func isTraceFile(path string) bool {
	return strings.HasSuffix(path, ".xt") || strings.HasSuffix(path, ".xt.gz")
}

func (w *Watcher) processExisting() {
	type existing struct {
		path    string
		modTime time.Time
	}
	var files []existing
	for _, pattern := range []string{"*.xt", "*.xt.gz"} {
		matches, err := filepath.Glob(filepath.Join(w.cfg.Dir, pattern))
		if err != nil {
			continue
		}
		for _, path := range matches {
			if info, err := os.Stat(path); err == nil {
				files = append(files, existing{path, info.ModTime()})
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files {
		w.schedule(f.path)
	}
}

func (w *Watcher) schedule(path string) {
	w.mu.Lock()
	st := w.files[path]
	if st == nil {
		st = &fileState{}
		w.files[path] = st
	}
	if st.running {
		st.dirty = true
		w.mu.Unlock()
		return
	}
	st.running = true
	st.dirty = false
	w.mu.Unlock()
	go w.ingestLoop(path, st)
}

func (w *Watcher) ingestLoop(path string, st *fileState) {
	failed := false
	for {
		info, complete, ok := w.waitReady(path)
		if !ok {
			w.mu.Lock()
			delete(w.files, path)
			w.mu.Unlock()
			w.store.ClearPending(path)
			return
		}

		w.mu.Lock()
		unchanged := info.Size() == st.size && info.ModTime().Equal(st.modTime)
		w.mu.Unlock()
		if !unchanged {
			failed = !w.ingest(path, info, complete, st)
		}

		w.mu.Lock()
		if st.dirty {
			st.dirty = false
			w.mu.Unlock()
			continue
		}
		st.running = false
		failure := st.failure
		w.mu.Unlock()
		if failed {
			w.store.SetPending(failure)
		} else {
			w.store.ClearPending(path)
		}
		return
	}
}

func (w *Watcher) waitReady(path string) (os.FileInfo, bool, bool) {
	gz := strings.HasSuffix(path, ".gz")
	var lastSize int64 = -1
	lastChange := time.Now()
	for {
		select {
		case <-w.done:
			return nil, false, false
		default:
		}

		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, false, false
			}
			time.Sleep(w.cfg.PollInterval)
			continue
		}

		size := info.Size()
		if size != lastSize {
			lastSize = size
			lastChange = time.Now()
		}
		w.store.SetPending(PendingIngest{Path: path, RunID: RunIDFromFilename(path), Size: size, State: "writing"})

		if size > 0 {
			if !gz && hasTraceEnd(path, size) {
				return info, true, true
			}
			if gz && time.Since(lastChange) >= w.cfg.GzipSettle {
				return info, true, true
			}
			if !gz && time.Since(lastChange) >= w.cfg.StallTimeout {
				return info, false, true
			}
		}
		time.Sleep(w.cfg.PollInterval)
	}
}

func HasTraceEnd(path string) bool {
	if strings.HasSuffix(path, ".gz") {
		return true
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return hasTraceEnd(path, info.Size())
}

func hasTraceEnd(path string, size int64) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	n := int64(128)
	if size < n {
		n = size
	}
	buf := make([]byte, n)
	read, err := f.ReadAt(buf, size-n)
	if err != nil && err != io.EOF {
		return false
	}
	return strings.Contains(string(buf[:read]), "TRACE END")
}

func (w *Watcher) ingest(path string, info os.FileInfo, complete bool, st *fileState) bool {
	w.parseSem <- struct{}{}
	defer func() { <-w.parseSem }()

	runID := RunIDFromFilename(path)
	w.store.SetPending(PendingIngest{Path: path, RunID: runID, Size: info.Size(), State: "parsing"})

	start := time.Now()
	traceStart, _ := parser.ReadTraceStart(path)
	cfg := w.cfg.Filter
	if runID != "" {
		opts := w.store.RunOptions(runID)
		if len(opts.Focus) > 0 {
			cfg = cfg.WithFocus(append(append([]string(nil), cfg.Focus...), opts.Focus...))
		}
		cfg = cfg.WithExcluded(opts.Excludes)
	}
	result, err := calltree.ParseTraceFile(path, cfg, w.cfg.PathPrefix, w.cfg.BuildOptions)
	if err != nil {
		reason := strings.ReplaceAll(err.Error(), path, MaskedPath(path))
		log.Printf("✗ Parse error %s: %s", MaskedName(path), reason)
		failure := PendingIngest{Path: path, RunID: runID, Size: info.Size(), State: "failed", Error: reason}
		w.store.SetPending(failure)
		w.mu.Lock()
		st.size, st.modTime, st.failure = info.Size(), info.ModTime(), failure
		w.mu.Unlock()
		return false
	}

	result.Timestamp = info.ModTime().Format(time.RFC3339)
	result.TraceFile = MaskedPath(path)
	var uri string
	result.HTTPMethod, uri = DetectURIFromFilename(path)
	result.URI = redact.URI(uri)
	result.RunID = runID
	key := artifactKey(path, traceStart)
	if !complete {
		result.Incomplete = true
		result.Warnings = append(result.Warnings, "no TRACE END: the file is still held open by a long-lived PHP process (FrankenPHP worker, daemon) or the process died; this is a partial snapshot, the raw file is kept")
	} else {
		w.retain(path, key, info.ModTime(), result)
	}

	w.store.Put(result, key, info.ModTime())
	w.mu.Lock()
	st.size, st.modTime = info.Size(), info.ModTime()
	w.mu.Unlock()

	method := result.HTTPMethod
	if method == "" {
		method = "???"
	}
	logURI := result.URI
	if logURI == "" {
		logURI = "(no URI in file name)"
	}
	log.Printf("✓ Trace parsed: %s %s — %d app calls (filtered from %d) in %s",
		method, logURI, result.FilteredCalls, result.TotalCalls, time.Since(start).Round(time.Millisecond))
	return true
}

type artifact struct {
	Key         string                `json:"key"`
	SourceMTime time.Time             `json:"source_mtime"`
	IngestedAt  time.Time             `json:"ingested_at"`
	Trace       *calltree.TraceResult `json:"trace"`
}

func artifactKey(path, traceStart string) string {
	sum := sha256.Sum256([]byte(path + "|" + traceStart))
	return hex.EncodeToString(sum[:])
}

func (w *Watcher) artifactDir() string {
	return ArtifactDir(w.cfg.Dir)
}

func ArtifactDir(traceDir string) string {
	return filepath.Join(traceDir, ".legacy-map", "artifacts")
}

func (w *Watcher) retain(rawPath, key string, sourceMTime time.Time, result *calltree.TraceResult) {
	if _, err := RetainArtifact(w.cfg.Dir, rawPath, key, sourceMTime, result, w.cfg.KeepRaw); err != nil {
		log.Printf("✗ %v — raw trace kept", err)
	}
}

func ArtifactKey(rawPath, traceStart string) string {
	return artifactKey(rawPath, traceStart)
}

func RetainArtifact(traceDir, rawPath, key string, sourceMTime time.Time, result *calltree.TraceResult, keepRaw bool) (string, error) {
	dir := ArtifactDir(traceDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot create %s: %w", dir, err)
	}
	target := filepath.Join(dir, key[:16]+".json")
	result.TraceFile = target
	data, err := json.Marshal(artifact{Key: key, SourceMTime: sourceMTime, IngestedAt: time.Now(), Trace: result})
	if err != nil {
		result.TraceFile = MaskedPath(rawPath)
		return "", fmt.Errorf("cannot encode artifact for %s: %w", MaskedName(rawPath), err)
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		result.TraceFile = MaskedPath(rawPath)
		return "", fmt.Errorf("cannot write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		result.TraceFile = MaskedPath(rawPath)
		return "", fmt.Errorf("cannot write %s: %w", target, err)
	}
	if keepRaw {
		return target, nil
	}
	if err := os.Remove(rawPath); err != nil && !os.IsNotExist(err) {
		log.Printf("⚠ Cannot delete raw trace %s: %v", MaskedName(rawPath), strings.ReplaceAll(err.Error(), rawPath, MaskedPath(rawPath)))
	}
	return target, nil
}

func (w *Watcher) loadArtifacts() {
	matches, err := filepath.Glob(filepath.Join(w.artifactDir(), "*.json"))
	if err != nil {
		return
	}
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var a artifact
		if err := json.Unmarshal(data, &a); err != nil || a.Trace == nil {
			log.Printf("⚠ Ignoring unreadable artifact %s", filepath.Base(path))
			continue
		}
		w.store.Put(a.Trace, a.Key, a.SourceMTime)
	}
	if len(matches) > 0 {
		log.Printf("✓ Loaded %d masked trace artifact(s) from %s", len(matches), w.artifactDir())
	}
}
