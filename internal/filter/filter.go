package filter

import (
	"strings"

	"github.com/drkilla/legacy-map/internal/parser"
)

// DefaultExcludedNamespaces is the list of namespaces excluded by default (layer 2).
var DefaultExcludedNamespaces = []string{
	// Symfony core
	`Symfony\`,
	`Doctrine\`,
	`Twig\`,
	`Monolog\`,
	`Psr\`,
	`Composer\`,
	`PhpParser\`,
	`PHPStan\`,
	`Webmozart\`,
	`DeepCopy\`,
	`ComposerAutoloaderInit`, // Composer generated autoloader class

	// Common bundles & libraries
	`OpenApi\`,
	`Nelmio\`,
	`Lexik\`,
	`Proxies\`,
	`GuzzleHttp\`,
	`Elasticsearch\`,
	`Lcobucci\`,
	`Ramsey\`,

	// PHP SOAP
	`SoapFault`,
	`SoapClient`,
	`SoapVar`,
}

// DefaultExcludedFunctions are exact function names to exclude.
var DefaultExcludedFunctions = map[string]bool{
	"require":      true,
	"require_once": true,
	"include":      true,
	"include_once": true,
}

// DefaultAppPrefixes is the default list of prefixes that identify application code.
var DefaultAppPrefixes = []string{`App\`}

// DefaultVendorPath is the path fragment that identifies vendor closures.
const DefaultVendorPath = "vendor/"

// Config holds the filter configuration.
type Config struct {
	// ExcludedNamespaces are namespace prefixes to exclude (layer 2).
	ExcludedNamespaces *Trie
	// ExcludedFunctions are exact function names to exclude.
	ExcludedFunctions map[string]bool
	// AppPrefixes are namespace prefixes that identify application code (for layer 3 collapse).
	AppPrefixes *Trie
	// VendorPath is the path fragment used to detect vendor closures (e.g. "vendor/").
	VendorPath string
	// KeepInternal keeps PHP internal functions if true (disables layer 1).
	KeepInternal bool
	Focus        []string
	excluded     []string
}

// NewDefaultConfig returns a Config with the default exclusion and app prefix lists.
func NewDefaultConfig() *Config {
	return &Config{
		excluded:           append([]string(nil), DefaultExcludedNamespaces...),
		ExcludedNamespaces: NewTrie(DefaultExcludedNamespaces),
		ExcludedFunctions:  DefaultExcludedFunctions,
		AppPrefixes:        NewTrie(DefaultAppPrefixes),
		VendorPath:         DefaultVendorPath,
	}
}

// NewConfig builds a Config from explicit namespace lists.
func NewConfig(excluded, appPrefixes []string) *Config {
	return &Config{
		excluded:           append([]string(nil), excluded...),
		ExcludedNamespaces: NewTrie(excluded),
		ExcludedFunctions:  DefaultExcludedFunctions,
		AppPrefixes:        NewTrie(appPrefixes),
		VendorPath:         DefaultVendorPath,
	}
}

// IsAppCode returns true if the function name belongs to application code.
func (c *Config) IsAppCode(funcName string) bool {
	return c.AppPrefixes.HasPrefix(funcName)
}

// isCompiledContainer detects Symfony's compiled DI container classes,
// which use a dynamic namespace like ContainerDmKuytK\, ContainerABC123\, etc.
// Pattern: "Container" + [A-Za-z0-9_]{4,20} + "\".
func isCompiledContainer(functionName string) bool {
	const prefix = "Container"
	if !strings.HasPrefix(functionName, prefix) {
		return false
	}
	idx := strings.Index(functionName, `\`)
	if idx == -1 {
		return false
	}
	hash := functionName[len(prefix):idx]
	if len(hash) < 4 || len(hash) > 20 {
		return false
	}
	for _, c := range hash {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

// IsExcluded returns true if the function should be excluded.
// Checks: namespace prefix, exact function name, vendor closures, compiled container.
func (c *Config) IsExcluded(funcName string) bool {
	// Compiled Symfony DI container (always-on, non-configurable framework noise)
	if isCompiledContainer(funcName) {
		return true
	}

	// Namespace prefix match
	if c.ExcludedNamespaces.HasPrefix(funcName) {
		return true
	}

	// Exact function name match (require, include, etc.)
	if c.ExcludedFunctions[funcName] {
		return true
	}

	// Vendor closures: {closure:/app/vendor/...}
	if c.VendorPath != "" && isVendorClosure(funcName, c.VendorPath) {
		return true
	}

	return false
}

// ShouldKeep returns true if a TraceEntry passes layers 1 and 2.
func (c *Config) ShouldKeep(e parser.TraceEntry) bool {
	// Only entry lines have function info — always keep exit/return for tree building
	if !e.IsEntry {
		return true
	}

	// Layer 1: exclude PHP internal functions
	if !c.KeepInternal && !e.UserDefined {
		return false
	}

	// Layer 2: exclude by namespace, function name, vendor closure
	if c.IsExcluded(e.FunctionName) {
		return false
	}

	return true
}

// StreamKeeper decides which entries to keep during streaming parse.
// On top of ShouldKeep (layers 1+2), it keeps excluded vendor calls made
// directly from kept app code: those are required by the tree builder to
// detect external calls (layer 3). Without this, stream-filtering would
// silently drop every external call from the output.
type StreamKeeper struct {
	cfg *Config
	// keptAppAtLevel tracks whether the most recent kept entry at each
	// stack depth was application code.
	keptAppAtLevel map[int]bool
	focusLevel     int
	Stats          StreamStats
}

type StreamStats struct {
	RawCalls            int
	DroppedInternal     int
	DroppedExcluded     int
	KeptBoundary        int
	KeptFocus           int
	ExcludedByNamespace map[string]int
}

// NewStreamKeeper creates a StreamKeeper for this config.
func (c *Config) NewStreamKeeper() *StreamKeeper {
	return &StreamKeeper{cfg: c, keptAppAtLevel: map[int]bool{}, Stats: StreamStats{ExcludedByNamespace: map[string]int{}}}
}

// Keep reports whether a streamed entry should be retained.
// Must be called in stream order (entries arrive depth-first).
func (k *StreamKeeper) Keep(e parser.TraceEntry) bool {
	if !e.IsEntry {
		return true
	}
	k.Stats.RawCalls++

	if k.focusLevel > 0 && e.Level <= k.focusLevel {
		k.focusLevel = 0
	}
	inFocus := k.focusLevel > 0
	if !inFocus && k.cfg.IsFocus(e.FunctionName) {
		k.focusLevel = e.Level
		inFocus = true
	}

	keep := k.cfg.ShouldKeep(e)
	isApp := keep && k.cfg.IsAppCode(e.FunctionName)

	if !keep && k.keptAppAtLevel[e.Level-1] && k.cfg.IsExcluded(e.FunctionName) {
		keep = true
		k.Stats.KeptBoundary++
	}
	if !keep && inFocus && e.UserDefined {
		keep = true
		k.Stats.KeptFocus++
	}
	if !keep {
		if !e.UserDefined && !k.cfg.KeepInternal {
			k.Stats.DroppedInternal++
		} else {
			k.Stats.DroppedExcluded++
			k.Stats.ExcludedByNamespace[topNamespace(e.FunctionName)]++
		}
	}

	k.keptAppAtLevel[e.Level] = isApp
	return keep
}

// FilterEntries applies layers 1 and 2 on a slice of TraceEntry.
// It returns only the entries that pass both filters.
func (c *Config) FilterEntries(entries []parser.TraceEntry) []parser.TraceEntry {
	kept := make([]parser.TraceEntry, 0, len(entries)/4)
	for _, e := range entries {
		if c.ShouldKeep(e) {
			kept = append(kept, e)
		}
	}
	return kept
}

// CountFiltered counts how many entry lines pass layers 1 and 2 (for stats).
func (c *Config) CountFiltered(entries []parser.TraceEntry) (total, filtered int) {
	for _, e := range entries {
		if !e.IsEntry {
			continue
		}
		total++
		if c.ShouldKeep(e) {
			filtered++
		}
	}
	return total, filtered
}

// isVendorClosure checks if a function name is a closure defined in vendor code.
// XDebug format: {closure:/app/vendor/composer/autoload_real.php:37-43}
func isVendorClosure(funcName, vendorPath string) bool {
	if !strings.HasPrefix(funcName, "{closure:") {
		return false
	}
	return strings.Contains(funcName, vendorPath)
}

func normalizeCallName(name string) string {
	return strings.ReplaceAll(name, "::", "->")
}

func (c *Config) WithFocus(patterns []string) *Config {
	cp := *c
	cp.Focus = nil
	for _, p := range patterns {
		if p = strings.TrimSpace(p); p != "" {
			cp.Focus = append(cp.Focus, normalizeCallName(p))
		}
	}
	return &cp
}

func (c *Config) WithExcluded(extra []string) *Config {
	if len(extra) == 0 {
		return c
	}
	cp := *c
	cp.excluded = append(append([]string(nil), c.excluded...), extra...)
	cp.ExcludedNamespaces = NewTrie(cp.excluded)
	return &cp
}

func (c *Config) IsFocus(funcName string) bool {
	if len(c.Focus) == 0 {
		return false
	}
	name := normalizeCallName(funcName)
	for _, p := range c.Focus {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func topNamespace(funcName string) string {
	if idx := strings.Index(funcName, `\`); idx != -1 {
		return funcName[:idx+1]
	}
	return funcName
}
