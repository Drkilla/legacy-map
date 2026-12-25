package watcher

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/drkilla/legacy-map/internal/calltree"
)

type storeEntry struct {
	result *calltree.TraceResult
	key    string
	at     time.Time
	seq    int
}

type PendingIngest struct {
	Path  string    `json:"path"`
	RunID string    `json:"run_id,omitempty"`
	Size  int64     `json:"size_bytes"`
	State string    `json:"state"`
	Error string    `json:"error,omitempty"`
	Since time.Time `json:"since"`
}

type Store struct {
	mu        sync.RWMutex
	entries   []storeEntry
	size      int
	seq       int
	sourceDir string
	pending   map[string]PendingIngest
	runOpts   map[string]RunOptions
}

type RunOptions struct {
	Focus    []string
	Excludes []string
}

func NewStore(size int) *Store {
	if size <= 0 {
		size = 20
	}
	return &Store{size: size, pending: map[string]PendingIngest{}, runOpts: map[string]RunOptions{}}
}

func (s *Store) Add(r *calltree.TraceResult) {
	s.Put(r, "", time.Now())
}

func (s *Store) Put(r *calltree.TraceResult, key string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	if key != "" {
		for i := range s.entries {
			if s.entries[i].key == key {
				s.entries = append(s.entries[:i], s.entries[i+1:]...)
				break
			}
		}
	}
	idx := sort.Search(len(s.entries), func(i int) bool { return s.entries[i].at.After(at) })
	s.entries = append(s.entries, storeEntry{})
	copy(s.entries[idx+1:], s.entries[idx:])
	s.entries[idx] = storeEntry{result: r, key: key, at: at, seq: s.seq}
	if len(s.entries) > s.size {
		s.entries = append([]storeEntry(nil), s.entries[len(s.entries)-s.size:]...)
	}
}

func (s *Store) Last(n int) []*calltree.TraceResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastN(n)
}

func (s *Store) lastN(n int) []*calltree.TraceResult {
	if n > len(s.entries) {
		n = len(s.entries)
	}
	if n <= 0 {
		return nil
	}
	results := make([]*calltree.TraceResult, n)
	for i := 0; i < n; i++ {
		results[i] = s.entries[len(s.entries)-1-i].result
	}
	return results
}

func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.seq
}

func (s *Store) WaitForNew(ctx context.Context, countBefore int) (*calltree.TraceResult, bool) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if added := s.AddedSince(countBefore); len(added) > 0 {
			return added[0], true
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-ticker.C:
		}
	}
}

func (s *Store) All() []*calltree.TraceResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastN(len(s.entries))
}

func (s *Store) SourceDir() string {
	return s.sourceDir
}

func (s *Store) FindRun(runID string) *calltree.TraceResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.entries) - 1; i >= 0; i-- {
		if s.entries[i].result.RunID == runID {
			return s.entries[i].result
		}
	}
	return nil
}

func (s *Store) WaitForRun(ctx context.Context, runID string) (*calltree.TraceResult, bool) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if t := s.FindRun(runID); t != nil {
			return t, true
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-ticker.C:
		}
	}
}

func (s *Store) AddedSince(countBefore int) []*calltree.TraceResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var added []storeEntry
	for _, e := range s.entries {
		if e.seq > countBefore {
			added = append(added, e)
		}
	}
	sort.Slice(added, func(i, j int) bool { return added[i].seq > added[j].seq })
	results := make([]*calltree.TraceResult, len(added))
	for i, e := range added {
		results[i] = e.result
	}
	return results
}

func (s *Store) SetPending(p PendingIngest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev, ok := s.pending[p.Path]; ok && p.Since.IsZero() {
		p.Since = prev.Since
	}
	if p.Since.IsZero() {
		p.Since = time.Now()
	}
	s.pending[p.Path] = p
}

func (s *Store) ClearPending(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, path)
}

func (s *Store) Pending() []PendingIngest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PendingIngest, 0, len(s.pending))
	for _, p := range s.pending {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

func (s *Store) PendingRun(runID string) (PendingIngest, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.pending {
		if p.RunID == runID {
			return p, true
		}
	}
	return PendingIngest{}, false
}

func (s *Store) SetRunOptions(runID string, opts RunOptions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runOpts[runID] = opts
}

func (s *Store) RunOptions(runID string) RunOptions {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runOpts[runID]
}
