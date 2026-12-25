package calltree

import (
	"fmt"
	"strings"

	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/parser"
	"github.com/drkilla/legacy-map/internal/redact"
)

// BuildOptions controls post-processing of the call tree.
type BuildOptions struct {
	ReturnsMode string // "value" (default, masked), "type", "none"
	Collapse    bool   // collapse trivial leaf calls (default: true)
	Reveal      bool
}

// CallNode represents a single function call in the filtered call tree.
type CallNode struct {
	FunctionName   string      `json:"function"`
	ClassName      string      `json:"class,omitempty"`
	MethodName     string      `json:"method,omitempty"`
	File           string      `json:"file"`
	Line           int         `json:"line"`
	Params         []string    `json:"params,omitempty"`
	ReturnValue    string      `json:"return,omitempty"`
	DurationMs     float64     `json:"duration_ms"`
	CallCount      int         `json:"call_count,omitempty"`      // >1 when repeated calls are merged
	RepeatCount    int         `json:"repeat_count,omitempty"`    // >1 when identical subtrees are collapsed
	CollapsedCalls []string    `json:"collapsed_calls,omitempty"` // unique method names when trivial calls are collapsed
	Children       []*CallNode `json:"children,omitempty"`
	ExternalCalls  []string    `json:"external_calls,omitempty"`
	External       bool        `json:"external,omitempty"`
	Focus          bool        `json:"focus,omitempty"`
	inFocus        bool
}

// TraceResult is the top-level output for a parsed and filtered trace.
type TraceResult struct {
	SchemaVersion    int           `json:"schema_version"`
	Scenario         string        `json:"scenario,omitempty"`
	Timestamp        string        `json:"timestamp"`
	TraceFile        string        `json:"trace_file"`
	RunID            string        `json:"run_id,omitempty"`
	HTTPMethod       string        `json:"http_method,omitempty"`
	URI              string        `json:"uri,omitempty"`
	TotalCalls       int           `json:"total_calls_raw"`
	FilteredCalls    int           `json:"total_calls_filtered"`
	DurationMs       float64       `json:"duration_ms"`
	Incomplete       bool          `json:"incomplete,omitempty"`
	ContainerRebuild *RebuildInfo  `json:"container_rebuild,omitempty"`
	Warnings         []string      `json:"warnings,omitempty"`
	FilterReport     *FilterReport `json:"filter_report,omitempty"`
	CallTree         *CallNode     `json:"call_tree"`
	ServicesUsed     []ServiceInfo `json:"services_involved"`
}

const SchemaVersion = 2

type FilterReport struct {
	RawCalls                   int           `json:"raw_calls"`
	DroppedInternal            int           `json:"dropped_internal"`
	DroppedExcluded            int           `json:"dropped_excluded"`
	KeptBoundaryCalls          int           `json:"kept_external_boundary_calls"`
	KeptFocusCalls             int           `json:"kept_focus_calls"`
	PromotedAppNodes           int           `json:"promoted_app_nodes"`
	TrivialCallsCollapsed      int           `json:"collapsed_trivial_calls"`
	RepeatedCallsMerged        int           `json:"merged_repeated_calls"`
	IdenticalSubtreesCollapsed int           `json:"collapsed_identical_subtrees"`
	ReturnLines                int           `json:"return_lines"`
	TopExcludedPrefixes        []PrefixCount `json:"top_excluded_prefixes,omitempty"`
}

type PrefixCount struct {
	Prefix string `json:"prefix"`
	Calls  int    `json:"calls"`
}

// ServiceInfo describes a service/class discovered in the trace.
type ServiceInfo struct {
	ClassName string `json:"class"`
	File      string `json:"file"`
	Role      string `json:"role"`
}

// buildNode is an intermediate node used during tree construction.
// It holds both entry and timing data before conversion to CallNode.
type buildNode struct {
	entry     parser.TraceEntry
	exitTime  float64
	returnVal string
	children  []*buildNode
	parent    *buildNode
}

// Build constructs a CallTree from raw trace entries and a filter config.
// It applies layer 3 collapse (vendor subtrees) and computes durations.
func Build(entries []parser.TraceEntry, cfg *filter.Config, pathPrefix string) *TraceResult {
	return BuildWithOptions(entries, cfg, 0, pathPrefix, nil)
}

// BuildWithOptions constructs a CallTree with configurable post-processing.
func BuildWithOptions(entries []parser.TraceEntry, cfg *filter.Config, totalRaw int, pathPrefix string, opts *BuildOptions) *TraceResult {
	if opts == nil {
		opts = &BuildOptions{ReturnsMode: "truncate", Collapse: true}
	}

	report := &FilterReport{RawCalls: totalRaw}
	if len(entries) == 0 {
		return &TraceResult{SchemaVersion: SchemaVersion, TotalCalls: totalRaw, FilterReport: report}
	}

	root, totalEntries := buildRawTree(entries)
	if totalRaw > 0 {
		totalEntries = totalRaw
	}
	report.RawCalls = totalEntries

	b := &treeBuilder{cfg: cfg, pathPrefix: pathPrefix, returnsMode: opts.ReturnsMode, reveal: opts.Reveal, report: report}
	callTree := b.convert(root)

	report.RepeatedCallsMerged += mergeRepeatedChildrenCounting(callTree)

	if opts.Collapse {
		report.TrivialCallsCollapsed += collapseTrivialCallsCounting(callTree)
		report.IdenticalSubtreesCollapsed += collapseRepetitiveSubtreesCounting(callTree)
	}

	services := collectServices(callTree)
	filteredCount := countNodes(callTree)

	var durationMs float64
	if root.exitTime > 0 && root.entry.Timestamp > 0 {
		durationMs = (root.exitTime - root.entry.Timestamp) * 1000
	}

	return &TraceResult{
		SchemaVersion: SchemaVersion,
		TotalCalls:    totalEntries,
		FilteredCalls: filteredCount,
		DurationMs:    durationMs,
		FilterReport:  report,
		CallTree:      callTree,
		ServicesUsed:  services,
	}
}

// BuildFromFiltered constructs a CallTree from pre-filtered trace entries.
// Entries should already have layers 1 & 2 applied (via filter.Config.ShouldKeep).
// totalRaw is the original unfiltered entry count (for stats).
func BuildFromFiltered(entries []parser.TraceEntry, cfg *filter.Config, totalRaw int, pathPrefix string, opts *BuildOptions) *TraceResult {
	return BuildWithOptions(entries, cfg, totalRaw, pathPrefix, opts)
}

// buildRawTree reconstructs the parent-child tree from flat TraceEntry lines
// using FunctionNr to match entry/exit/return.
func buildRawTree(entries []parser.TraceEntry) (*buildNode, int) {
	// Sentinel root
	root := &buildNode{
		entry: parser.TraceEntry{Level: 0, FunctionName: "<root>"},
	}

	// Index entry nodes by FunctionNr for exit/return matching
	nodeByFuncNr := map[int]*buildNode{}
	current := root
	totalEntries := 0

	for _, e := range entries {
		if e.IsEntry {
			totalEntries++
			node := &buildNode{entry: e, parent: current}
			current.children = append(current.children, node)
			nodeByFuncNr[e.FunctionNr] = node
			current = node
		} else if e.IsExit {
			if n, ok := nodeByFuncNr[e.FunctionNr]; ok {
				n.exitTime = e.Timestamp
			}
			// Walk back up: current might have been a deeper child
			if n, ok := nodeByFuncNr[e.FunctionNr]; ok && n.parent != nil {
				current = n.parent
			}
		} else if e.IsReturn {
			if n, ok := nodeByFuncNr[e.FunctionNr]; ok {
				n.returnVal = e.ReturnValue
			}
		}
	}

	// Set root exit time from last exit
	if root.exitTime == 0 && len(root.children) > 0 {
		// Use the first child (usually {main}) as the effective root
		main := root.children[0]
		root.entry.Timestamp = main.entry.Timestamp
		root.exitTime = main.exitTime
	}

	return root, totalEntries
}

type treeBuilder struct {
	cfg         *filter.Config
	pathPrefix  string
	returnsMode string
	reveal      bool
	report      *FilterReport
}

func (b *treeBuilder) convert(bn *buildNode) *CallNode {
	if bn == nil {
		return nil
	}

	if bn.entry.FunctionName == "<root>" {
		if len(bn.children) == 0 {
			return nil
		}
		if len(bn.children) == 1 {
			return b.convert(bn.children[0])
		}
		node := &CallNode{FunctionName: "{root}"}
		for _, child := range bn.children {
			if cn := b.convert(child); cn != nil {
				node.Children = append(node.Children, cn)
			}
		}
		return node
	}

	if b.cfg.IsFocus(bn.entry.FunctionName) {
		return b.focusSubtree(bn, true)
	}

	isApp := b.cfg.IsAppCode(bn.entry.FunctionName)
	isExcluded := b.cfg.IsExcluded(bn.entry.FunctionName)
	isInternal := !bn.entry.UserDefined

	if isExcluded || isInternal {
		promoted := b.promote(bn)
		if len(promoted) == 0 {
			return nil
		}
		return &CallNode{Children: promoted}
	}

	node := entryToCallNode(bn, b.pathPrefix, b.returnsMode, false)
	extSeen := map[string]bool{}
	addExternal := func(child *buildNode) {
		name := child.entry.FunctionName
		if !extSeen[name] {
			extSeen[name] = true
			node.ExternalCalls = append(node.ExternalCalls, name)
		}
		node.Children = append(node.Children, &CallNode{
			FunctionName: name,
			External:     true,
			DurationMs:   duration(child),
			Children:     b.promote(child),
		})
	}

	for _, child := range bn.children {
		name := child.entry.FunctionName
		childIsInternal := !child.entry.UserDefined
		switch {
		case b.cfg.IsFocus(name) && !childIsInternal:
			node.Children = append(node.Children, b.focusSubtree(child, true))
		case b.cfg.IsAppCode(name):
			if cn := b.convert(child); cn != nil {
				node.Children = append(node.Children, cn)
			}
		case childIsInternal:
			node.Children = append(node.Children, b.promote(child)...)
		case isApp:
			addExternal(child)
		case b.cfg.IsExcluded(name):
			node.Children = append(node.Children, b.promote(child)...)
		default:
			if cn := b.convert(child); cn != nil {
				node.Children = append(node.Children, cn)
			}
		}
	}

	return node
}

func (b *treeBuilder) promote(bn *buildNode) []*CallNode {
	var promoted []*CallNode
	for _, child := range bn.children {
		name := child.entry.FunctionName
		switch {
		case b.cfg.IsFocus(name) && child.entry.UserDefined:
			promoted = append(promoted, b.focusSubtree(child, true))
		case b.cfg.IsAppCode(name):
			if cn := b.convert(child); cn != nil {
				b.report.PromotedAppNodes++
				promoted = append(promoted, cn)
			}
		default:
			promoted = append(promoted, b.promote(child)...)
		}
	}
	return promoted
}

func (b *treeBuilder) focusSubtree(bn *buildNode, root bool) *CallNode {
	node := entryToCallNode(bn, b.pathPrefix, b.returnsMode, b.reveal)
	node.Focus = root
	node.inFocus = true
	node.Children = b.focusChildren(bn)
	return node
}

func (b *treeBuilder) focusChildren(bn *buildNode) []*CallNode {
	var out []*CallNode
	for _, child := range bn.children {
		if !child.entry.UserDefined {
			out = append(out, b.focusChildren(child)...)
			continue
		}
		out = append(out, b.focusSubtree(child, false))
	}
	return out
}

func duration(bn *buildNode) float64 {
	if bn.exitTime > 0 && bn.entry.Timestamp > 0 {
		return (bn.exitTime - bn.entry.Timestamp) * 1000
	}
	return 0
}

// entryToCallNode creates a CallNode from a buildNode.
func entryToCallNode(bn *buildNode, pathPrefix string, returnsMode string, reveal bool) *CallNode {
	className, methodName := splitFunctionName(bn.entry.FunctionName)

	file := bn.entry.Filename
	if pathPrefix != "" {
		file = strings.TrimPrefix(file, pathPrefix)
	}

	value := redact.Mask
	if reveal {
		value = redact.Reveal
	}

	var retVal string
	switch returnsMode {
	case "none":
	case "type":
		if redact.Mask(bn.returnVal) == "masked" {
			retVal = "masked"
		} else {
			retVal = ExtractType(bn.returnVal)
		}
	default:
		retVal = value(bn.returnVal)
	}

	var params []string
	if len(bn.entry.Params) > 0 {
		params = make([]string, len(bn.entry.Params))
		for i, p := range bn.entry.Params {
			params[i] = value(p)
		}
	}

	return &CallNode{
		FunctionName: bn.entry.FunctionName,
		ClassName:    className,
		MethodName:   methodName,
		File:         file,
		Line:         bn.entry.LineNumber,
		Params:       params,
		ReturnValue:  retVal,
		DurationMs:   duration(bn),
	}
}

// ExtractType extracts the type from an XDebug return value string.
func ExtractType(val string) string {
	if val == "" {
		return ""
	}
	if val == "TRUE" || val == "FALSE" {
		return "bool"
	}
	if val == "NULL" {
		return "null"
	}
	if strings.HasPrefix(val, "'") {
		return "string"
	}
	if strings.HasPrefix(val, "array(") {
		if idx := strings.Index(val, ")"); idx != -1 {
			return val[:idx+1]
		}
		return "array"
	}
	if strings.HasPrefix(val, "class ") {
		parts := strings.Fields(val)
		if len(parts) >= 2 {
			fqcn := parts[1]
			if idx := strings.LastIndex(fqcn, "\\"); idx != -1 {
				return fqcn[idx+1:]
			}
			return fqcn
		}
	}
	if len(val) > 0 && (val[0] >= '0' && val[0] <= '9' || val[0] == '-') {
		if strings.Contains(val, ".") {
			return "float"
		}
		return "int"
	}
	return truncate(val, 50)
}

const maxValueLen = 200

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// splitFunctionName extracts class and method from "Class->method" or "Class::method".
func splitFunctionName(name string) (className, methodName string) {
	if idx := strings.Index(name, "->"); idx != -1 {
		return name[:idx], name[idx+2:]
	}
	if idx := strings.Index(name, "::"); idx != -1 {
		return name[:idx], name[idx+2:]
	}
	return "", name
}

// detectRole determines the role of a class based on naming conventions.
func detectRole(className, file string) string {
	combined := className + "|" + file
	switch {
	case strings.Contains(combined, "Controller"):
		return "controller"
	case strings.Contains(combined, "Repository"):
		return "repository"
	case strings.Contains(combined, "Entity") || strings.Contains(combined, "Model"):
		return "entity"
	case strings.Contains(combined, "EventListener") || strings.Contains(combined, "EventSubscriber"):
		return "event_listener"
	case strings.Contains(combined, "Command"):
		return "command_handler"
	case strings.Contains(combined, "Query"):
		return "query_handler"
	default:
		return "service"
	}
}

// collectServices walks the call tree and extracts unique ServiceInfo entries.
func collectServices(node *CallNode) []ServiceInfo {
	if node == nil {
		return nil
	}
	seen := map[string]bool{}
	var services []ServiceInfo
	walkServices(node, seen, &services)
	return services
}

func walkServices(node *CallNode, seen map[string]bool, services *[]ServiceInfo) {
	if node.ClassName != "" && !seen[node.ClassName] {
		seen[node.ClassName] = true
		*services = append(*services, ServiceInfo{
			ClassName: node.ClassName,
			File:      node.File,
			Role:      detectRole(node.ClassName, node.File),
		})
	}
	for _, child := range node.Children {
		walkServices(child, seen, services)
	}
}

// countNodes counts the number of CallNodes in the tree.
func countNodes(node *CallNode) int {
	if node == nil {
		return 0
	}
	count := 1
	if node.External {
		count = 0
	}
	for _, child := range node.Children {
		count += countNodes(child)
	}
	return count
}

func mergeRepeatedChildren(node *CallNode) {
	mergeRepeatedChildrenCounting(node)
}

func mergeRepeatedChildrenCounting(node *CallNode) int {
	if node == nil || node.inFocus {
		return 0
	}

	merges := 0
	for _, child := range node.Children {
		merges += mergeRepeatedChildrenCounting(child)
	}

	if len(node.Children) < 2 {
		return merges
	}

	merged := make([]*CallNode, 0, len(node.Children))
	i := 0
	for i < len(node.Children) {
		current := node.Children[i]
		count := 1
		totalDuration := current.DurationMs

		extSeen := map[string]bool{}
		for _, e := range current.ExternalCalls {
			extSeen[e] = true
		}

		j := i + 1
		for j < len(node.Children) && !current.inFocus && !node.Children[j].inFocus &&
			node.Children[j].FunctionName == current.FunctionName && node.Children[j].External == current.External {
			count++
			totalDuration += node.Children[j].DurationMs
			current.Children = append(current.Children, node.Children[j].Children...)
			for _, e := range node.Children[j].ExternalCalls {
				if !extSeen[e] {
					extSeen[e] = true
					current.ExternalCalls = append(current.ExternalCalls, e)
				}
			}
			j++
		}

		if count > 1 {
			current.CallCount = count
			current.DurationMs = totalDuration
			merges += count - 1
		}
		merged = append(merged, current)
		i = j
	}

	node.Children = merged
	return merges
}

func collapseTrivialCalls(node *CallNode) {
	collapseTrivialCallsCounting(node)
}

func collapseTrivialCallsCounting(node *CallNode) int {
	if node == nil || node.inFocus || len(node.Children) == 0 {
		return 0
	}

	collapsed := 0
	var trivial []*CallNode
	for _, child := range node.Children {
		if isTrivialSubtree(child) {
			trivial = append(trivial, child)
		} else {
			collapsed += collapseTrivialCallsCounting(child)
		}
	}

	if len(trivial) <= 5 {
		return collapsed
	}

	var totalDuration float64
	var totalCount int
	seen := map[string]bool{}
	var uniqueNames []string
	for _, t := range trivial {
		totalDuration += t.DurationMs
		count := t.CallCount
		if count == 0 {
			count = 1
		}
		totalCount += count
		collectTrivialNames(t, seen, &uniqueNames)
	}
	summary := &CallNode{
		FunctionName:   fmt.Sprintf("[%d trivial calls collapsed]", totalCount),
		CollapsedCalls: uniqueNames,
		CallCount:      totalCount,
		DurationMs:     totalDuration,
	}

	isTrivial := map[*CallNode]bool{}
	for _, t := range trivial {
		isTrivial[t] = true
	}
	children := make([]*CallNode, 0, len(node.Children)-len(trivial)+1)
	placed := false
	for _, child := range node.Children {
		if !isTrivial[child] {
			children = append(children, child)
			continue
		}
		if !placed {
			children = append(children, summary)
			placed = true
		}
	}
	node.Children = children
	return collapsed + totalCount
}

// isTrivialMethod returns true if the node itself looks trivial: a short
// accessor/hydrator/constructor under 1ms. Does not look at children.
func isTrivialMethod(node *CallNode) bool {
	if node.External || node.inFocus || node.DurationMs > 1.0 {
		return false
	}
	method := node.MethodName
	return strings.HasPrefix(method, "get") ||
		strings.HasPrefix(method, "set") ||
		strings.HasPrefix(method, "is") ||
		strings.HasPrefix(method, "has") ||
		method == "toDomain" ||
		method == "toArray" ||
		method == "__construct" ||
		method == "__toString" ||
		method == "__destruct"
}

// isTrivialSubtree returns true if the node AND all its descendants are
// trivial. A constructor whose body only assigns properties is trivial;
// a constructor that triggers an HTTP call is not (one of its descendants
// will fail isTrivialMethod).
func isTrivialSubtree(node *CallNode) bool {
	if !isTrivialMethod(node) {
		return false
	}
	for _, child := range node.Children {
		if !isTrivialSubtree(child) {
			return false
		}
	}
	return true
}

// collectTrivialNames walks a trivial subtree and appends every unique
// method name it encounters into uniqueNames (via the seen set).
func collectTrivialNames(node *CallNode, seen map[string]bool, uniqueNames *[]string) {
	if !seen[node.FunctionName] {
		seen[node.FunctionName] = true
		*uniqueNames = append(*uniqueNames, node.FunctionName)
	}
	for _, child := range node.Children {
		collectTrivialNames(child, seen, uniqueNames)
	}
}

// collapseRepetitiveSubtrees detects sibling nodes with structurally identical
// subtrees and replaces them with a single representative annotated with RepeatCount.
// "Structurally identical" means same FunctionName and same recursive child structure;
// params, return values, and durations are ignored.
func collapseRepetitiveSubtrees(node *CallNode) {
	collapseRepetitiveSubtreesCounting(node)
}

func collapseRepetitiveSubtreesCounting(node *CallNode) int {
	if node == nil || node.inFocus || len(node.Children) == 0 {
		return 0
	}

	collapsed := 0
	for _, child := range node.Children {
		collapsed += collapseRepetitiveSubtreesCounting(child)
	}

	if len(node.Children) < 3 {
		return collapsed
	}

	groups := map[string][]*CallNode{}
	for _, child := range node.Children {
		if child.inFocus {
			continue
		}
		sig := subtreeSignature(child)
		groups[sig] = append(groups[sig], child)
	}

	repeated := map[string]bool{}
	for sig, g := range groups {
		if len(g) > 2 {
			repeated[sig] = true
		}
	}
	if len(repeated) == 0 {
		return collapsed
	}

	seen := map[string]bool{}
	result := make([]*CallNode, 0, len(node.Children))
	for _, child := range node.Children {
		if child.inFocus {
			result = append(result, child)
			continue
		}
		sig := subtreeSignature(child)
		if !repeated[sig] {
			result = append(result, child)
			continue
		}
		if seen[sig] {
			continue
		}
		seen[sig] = true

		group := groups[sig]
		representative := group[0]
		var totalDuration float64
		for _, n := range group {
			totalDuration += n.DurationMs
		}
		representative.DurationMs = totalDuration
		representative.RepeatCount = len(group)
		collapsed += len(group) - 1
		result = append(result, representative)
	}

	node.Children = result
	return collapsed
}

// subtreeSignature generates a string key representing the structural shape
// of a subtree (function names and child structure only — no params/returns/durations).
func subtreeSignature(node *CallNode) string {
	var buf strings.Builder
	buildSignature(node, &buf)
	return buf.String()
}

func buildSignature(node *CallNode, buf *strings.Builder) {
	if node.External {
		buf.WriteString("⤷")
	}
	buf.WriteString(node.FunctionName)
	if len(node.Children) > 0 {
		buf.WriteByte('(')
		for i, child := range node.Children {
			if i > 0 {
				buf.WriteByte(',')
			}
			buildSignature(child, buf)
		}
		buf.WriteByte(')')
	}
}
