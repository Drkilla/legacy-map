package calltree

import (
	"fmt"

	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/parser"
)

func ParseTraceFile(path string, cfg *filter.Config, pathPrefix string, opts *BuildOptions) (*TraceResult, error) {
	f, err := parser.OpenTraceFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var totalRaw int
	var kept []parser.TraceEntry
	keptFunctions := make(map[int]bool)
	keeper := cfg.NewStreamKeeper()

	err = parser.ParseStream(f, func(e parser.TraceEntry) error {
		if e.IsEntry {
			totalRaw++
			if keeper.Keep(e) {
				keptFunctions[e.FunctionNr] = true
				kept = append(kept, e)
			}
			return nil
		}
		if keptFunctions[e.FunctionNr] {
			kept = append(kept, e)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	result := BuildFromFiltered(kept, cfg, totalRaw, pathPrefix, opts)
	result.TraceFile = path
	return result, nil
}
