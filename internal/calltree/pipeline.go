package calltree

import (
	"fmt"
	"sort"

	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/parser"
)

const containerCompile = `Symfony\Component\DependencyInjection\ContainerBuilder->compile`

type RebuildInfo struct {
	Compilations int `json:"compilations"`
	Calls        int `json:"calls"`
}

func ParseTraceFile(path string, cfg *filter.Config, pathPrefix string, opts *BuildOptions) (*TraceResult, error) {
	f, err := parser.OpenTraceFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var totalRaw, returnLines, compileLevel, compilations, compileCalls int
	var kept []parser.TraceEntry
	keptFunctions := make(map[int]bool)
	keeper := cfg.NewStreamKeeper()

	err = parser.ParseStream(f, func(e parser.TraceEntry) error {
		if e.IsEntry {
			totalRaw++
			if compileLevel > 0 && e.Level <= compileLevel {
				compileLevel = 0
			}
			if compileLevel > 0 {
				compileCalls++
			} else if e.FunctionName == containerCompile {
				compileLevel = e.Level
				compilations++
				compileCalls++
			}
			if keeper.Keep(e) {
				keptFunctions[e.FunctionNr] = true
				kept = append(kept, e)
			}
			return nil
		}
		if e.IsReturn {
			returnLines++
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
	applyStreamStats(result.FilterReport, keeper.Stats, returnLines)
	if compilations > 0 {
		result.ContainerRebuild = &RebuildInfo{Compilations: compilations, Calls: compileCalls}
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"the Symfony container was recompiled during this trace (%d of %d calls, %.0f%%): the trace mostly shows the compilation, not the flow; warm the cache first (bin/console cache:warmup or an untraced request, done by default by run, trace_command and trigger_trace) and trace again",
			compileCalls, totalRaw, 100*float64(compileCalls)/float64(max(totalRaw, 1))))
	}
	if returnLines == 0 && (opts == nil || opts.ReturnsMode != "none") {
		result.Warnings = append(result.Warnings, "the trace has no return values (xdebug.collect_return is off): set xdebug.collect_return=1 to see what functions returned")
	}
	return result, nil
}

func applyStreamStats(rep *FilterReport, st filter.StreamStats, returnLines int) {
	if rep == nil {
		return
	}
	rep.RawCalls = st.RawCalls
	rep.DroppedInternal = st.DroppedInternal
	rep.DroppedExcluded = st.DroppedExcluded
	rep.KeptBoundaryCalls = st.KeptBoundary
	rep.KeptFocusCalls = st.KeptFocus
	rep.ReturnLines = returnLines
	for ns, n := range st.ExcludedByNamespace {
		rep.TopExcludedPrefixes = append(rep.TopExcludedPrefixes, PrefixCount{Prefix: ns, Calls: n})
	}
	sort.Slice(rep.TopExcludedPrefixes, func(i, j int) bool {
		a, b := rep.TopExcludedPrefixes[i], rep.TopExcludedPrefixes[j]
		if a.Calls != b.Calls {
			return a.Calls > b.Calls
		}
		return a.Prefix < b.Prefix
	})
	if len(rep.TopExcludedPrefixes) > 5 {
		rep.TopExcludedPrefixes = rep.TopExcludedPrefixes[:5]
	}
}
