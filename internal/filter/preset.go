package filter

import (
	"fmt"
	"sort"
	"strings"
)

// presetExcludes maps a framework preset name to extra namespaces excluded
// on top of DefaultExcludedNamespaces (which already covers the Symfony
// ecosystem — Laravel reuses Symfony components, so defaults always apply).
var presetExcludes = map[string][]string{
	"symfony": nil, // defaults already cover Symfony
	"laravel": {
		`Illuminate\`,
		`Laravel\`,
		`Livewire\`,
		`Carbon\`,
		`League\`,
		`Whoops\`,
		`Dotenv\`,
		`Egulias\`,
		`Faker\`,
		`Hamcrest\`,
		`GrahamCampbell\`,
	},
	"phpunit": {
		`PHPUnit\`,
		`SebastianBergmann\`,
		`TheSeer\`,
		`PharIo\`,
		`staabm\`,
		`Prophecy\`,
		`Mockery\`,
	},
}

// PresetExcludes returns the extra excluded namespaces for a framework
// preset. An empty name is valid and returns nothing.
func PresetExcludes(names string) ([]string, error) {
	var all []string
	for _, name := range strings.Split(names, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		extra, ok := presetExcludes[strings.ToLower(name)]
		if !ok {
			available := make([]string, 0, len(presetExcludes))
			for k := range presetExcludes {
				available = append(available, k)
			}
			sort.Strings(available)
			return nil, fmt.Errorf("unknown preset %q (available: %s)", name, strings.Join(available, ", "))
		}
		all = append(all, extra...)
	}
	return all, nil
}
