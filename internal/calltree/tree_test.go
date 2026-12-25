package calltree

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/drkilla/legacy-map/internal/filter"
	"github.com/drkilla/legacy-map/internal/parser"
)

const testFixturePath = "../../testdata/simple.xt"

func TestBuild_Fixture(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()
	result := Build(entries, cfg, "/var/www/app/")

	if result.TotalCalls != 10 {
		t.Errorf("expected 10 total calls, got %d", result.TotalCalls)
	}

	if result.CallTree == nil {
		t.Fatal("call tree is nil")
	}

	// Root should be {main}
	if result.CallTree.FunctionName != "{main}" {
		t.Errorf("expected root {main}, got %q", result.CallTree.FunctionName)
	}

	// Duration should be > 0
	if result.DurationMs <= 0 {
		t.Errorf("expected positive duration, got %f", result.DurationMs)
	}
}

func TestBuild_Fixture_AppNodesOnly(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()
	result := Build(entries, cfg, "/var/www/app/")

	// Walk the tree and verify no Doctrine/Symfony/internal nodes exist as children
	assertNoExcluded(t, result.CallTree, cfg)
}

func assertNoExcluded(t *testing.T, node *CallNode, cfg *filter.Config) {
	t.Helper()
	if node == nil {
		return
	}
	for _, child := range node.Children {
		if cfg.IsExcluded(child.FunctionName) && !child.External {
			t.Errorf("excluded function in tree: %s", child.FunctionName)
		}
		if child.FunctionName == "strlen" || child.FunctionName == "array_map" {
			t.Errorf("internal PHP function in tree: %s", child.FunctionName)
		}
		assertNoExcluded(t, child, cfg)
	}
}

func TestBuild_Fixture_ExternalCalls(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()
	result := Build(entries, cfg, "/var/www/app/")

	// Find ReservationRepository->save — it should have Doctrine external calls
	repo := findNode(result.CallTree, `App\Repository\ReservationRepository->save`)
	if repo == nil {
		t.Fatal("could not find ReservationRepository->save in tree")
	}
	if len(repo.ExternalCalls) == 0 {
		t.Error("ReservationRepository->save should have external calls (Doctrine)")
	}

	found := false
	for _, ec := range repo.ExternalCalls {
		if ec == `Doctrine\ORM\EntityManagerInterface->persist` {
			found = true
		}
	}
	if !found {
		t.Errorf("expected Doctrine persist in external calls, got %v", repo.ExternalCalls)
	}
}

func TestBuild_Fixture_Services(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()
	result := Build(entries, cfg, "/var/www/app/")

	roles := map[string]string{}
	for _, s := range result.ServicesUsed {
		roles[s.ClassName] = s.Role
	}

	expected := map[string]string{
		`App\Controller\ReservationController`: "controller",
		`App\Service\ReservationService`:       "service",
		`App\Entity\Reservation`:               "entity",
		`App\Repository\ReservationRepository`: "repository",
	}

	for cls, role := range expected {
		got, ok := roles[cls]
		if !ok {
			t.Errorf("missing service: %s", cls)
			continue
		}
		if got != role {
			t.Errorf("service %s: expected role %q, got %q", cls, role, got)
		}
	}
}

func TestBuild_Fixture_RelativePaths(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()
	result := Build(entries, cfg, "/var/www/app/")

	// Walk and check no absolute paths remain
	assertRelativePaths(t, result.CallTree)
}

func assertRelativePaths(t *testing.T, node *CallNode) {
	t.Helper()
	if node == nil {
		return
	}
	if len(node.File) > 0 && node.File[0] == '/' {
		t.Errorf("absolute path found: %s", node.File)
	}
	for _, child := range node.Children {
		assertRelativePaths(t, child)
	}
}

func TestBuild_Fixture_ReturnValues(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()
	result := Build(entries, cfg, "/var/www/app/")

	repo := findNode(result.CallTree, `App\Repository\ReservationRepository->save`)
	if repo == nil {
		t.Fatal("could not find ReservationRepository->save")
	}
	if repo.ReturnValue != "TRUE" {
		t.Errorf("expected return value 'TRUE', got %q", repo.ReturnValue)
	}
}

func TestSplitFunctionName(t *testing.T) {
	tests := []struct {
		input                 string
		wantClass, wantMethod string
	}{
		{`App\Service\Foo->bar`, `App\Service\Foo`, "bar"},
		{`App\Service\Foo::staticMethod`, `App\Service\Foo`, "staticMethod"},
		{"strlen", "", "strlen"},
		{"{main}", "", "{main}"},
	}
	for _, tt := range tests {
		cls, method := splitFunctionName(tt.input)
		if cls != tt.wantClass || method != tt.wantMethod {
			t.Errorf("splitFunctionName(%q) = (%q, %q), want (%q, %q)",
				tt.input, cls, method, tt.wantClass, tt.wantMethod)
		}
	}
}

func TestDetectRole(t *testing.T) {
	tests := []struct {
		className string
		file      string
		want      string
	}{
		{`App\Controller\FooController`, "src/Controller/FooController.php", "controller"},
		{`App\Repository\BarRepository`, "src/Repository/BarRepository.php", "repository"},
		{`App\Entity\Baz`, "src/Entity/Baz.php", "entity"},
		{`App\EventListener\FooListener`, "", "event_listener"},
		{`App\EventSubscriber\BarSubscriber`, "", "event_listener"},
		{`App\Command\DoStuffCommand`, "", "command_handler"},
		{`App\Query\GetStuffQuery`, "", "query_handler"},
		{`App\Service\Whatever`, "", "service"},
	}
	for _, tt := range tests {
		got := detectRole(tt.className, tt.file)
		if got != tt.want {
			t.Errorf("detectRole(%q, %q) = %q, want %q", tt.className, tt.file, got, tt.want)
		}
	}
}

func findNode(node *CallNode, funcName string) *CallNode {
	if node == nil {
		return nil
	}
	if node.FunctionName == funcName {
		return node
	}
	for _, child := range node.Children {
		if found := findNode(child, funcName); found != nil {
			return found
		}
	}
	return nil
}

// --- Real trace integration test ---

// realTraceDir is configured via the LEGACY_MAP_REAL_TRACES env var.
func realTraceDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("LEGACY_MAP_REAL_TRACES")
	if dir == "" {
		t.Skip("LEGACY_MAP_REAL_TRACES not set — skipping real trace integration test")
	}
	return dir
}

func TestBuild_RealTrace(t *testing.T) {
	dir := realTraceDir(t)
	files, err := filepath.Glob(filepath.Join(dir, "*.xt"))
	if err != nil || len(files) == 0 {
		t.Skipf("no .xt files in %s", dir)
	}

	cfg := filter.NewDefaultConfig()

	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			entries, err := parser.ParseFile(path)
			if err != nil {
				t.Fatalf("ParseFile: %v", err)
			}

			result := Build(entries, cfg, "/app/")

			fmt.Printf("  %s\n", name)
			fmt.Printf("    Raw calls:      %d\n", result.TotalCalls)
			fmt.Printf("    Tree nodes:     %d\n", result.FilteredCalls)
			fmt.Printf("    Duration:       %.1f ms\n", result.DurationMs)
			fmt.Printf("    Services:       %d\n", len(result.ServicesUsed))

			for _, s := range result.ServicesUsed {
				fmt.Printf("      [%s] %s\n", s.Role, s.ClassName)
			}

			if result.CallTree == nil {
				t.Error("call tree is nil")
				return
			}

			// Dump first 2 levels of tree as JSON for visibility
			preview := shallowCopy(result.CallTree, 2)
			b, _ := json.MarshalIndent(preview, "    ", "  ")
			fmt.Printf("    Tree preview:\n    %s\n", string(b))
		})
	}
}

// shallowCopy returns a copy of the tree truncated at maxDepth.
func shallowCopy(node *CallNode, maxDepth int) *CallNode {
	if node == nil || maxDepth < 0 {
		return nil
	}
	cp := *node
	cp.Children = nil
	cp.ExternalCalls = node.ExternalCalls
	if maxDepth > 0 {
		for _, child := range node.Children {
			if sc := shallowCopy(child, maxDepth-1); sc != nil {
				cp.Children = append(cp.Children, sc)
			}
		}
	} else if len(node.Children) > 0 {
		cp.Children = []*CallNode{{FunctionName: fmt.Sprintf("... %d more children", len(node.Children))}}
	}
	return &cp
}

func TestExtractType(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"", ""},
		{"TRUE", "bool"},
		{"FALSE", "bool"},
		{"NULL", "null"},
		{"'hello world'", "string"},
		{"42", "int"},
		{"-7", "int"},
		{"3.14", "float"},
		{"-0.5", "float"},
		{"array(3) { [0]=> ... }", "array(3)"},
		{"array(0) {}", "array(0)"},
		{`class App\Domain\Customer\CustomerDetailReadModel { ... }`, "CustomerDetailReadModel"},
		{`class stdClass { ... }`, "stdClass"},
		{"???", "???"},
	}
	for _, tt := range tests {
		got := ExtractType(tt.input)
		if got != tt.want {
			t.Errorf("ExtractType(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestCollapseTrivialCalls(t *testing.T) {
	// Build a parent with 10 trivial getters and 2 significant children
	parent := &CallNode{
		FunctionName: `App\Repository\CaseRepository->findAll`,
		ClassName:    `App\Repository\CaseRepository`,
		MethodName:   "findAll",
	}

	for i := 0; i < 10; i++ {
		parent.Children = append(parent.Children, &CallNode{
			FunctionName: fmt.Sprintf(`App\Entity\Case->getId`),
			ClassName:    `App\Entity\Case`,
			MethodName:   "getId",
			DurationMs:   0.01,
		})
	}
	parent.Children = append(parent.Children, &CallNode{
		FunctionName: `App\Service\CaseService->process`,
		ClassName:    `App\Service\CaseService`,
		MethodName:   "process",
		DurationMs:   50.0,
	})

	collapseTrivialCalls(parent)

	// Should have 2 children: the significant one + 1 collapsed summary
	if len(parent.Children) != 2 {
		t.Fatalf("expected 2 children after collapse, got %d", len(parent.Children))
	}

	// Find the summary node
	var summary *CallNode
	for _, c := range parent.Children {
		if len(c.CollapsedCalls) > 0 {
			summary = c
		}
	}
	if summary == nil {
		t.Fatal("no collapsed summary node found")
	}
	if summary.CallCount != 10 {
		t.Errorf("expected CallCount=10, got %d", summary.CallCount)
	}
	if len(summary.CollapsedCalls) != 1 {
		t.Errorf("expected 1 unique collapsed call, got %d: %v", len(summary.CollapsedCalls), summary.CollapsedCalls)
	}
}

func TestCollapseTrivialCalls_FewTrivials_NoCollapse(t *testing.T) {
	parent := &CallNode{FunctionName: "parent"}
	for i := 0; i < 3; i++ {
		parent.Children = append(parent.Children, &CallNode{
			FunctionName: `App\Entity\Foo->getName`,
			MethodName:   "getName",
			DurationMs:   0.01,
		})
	}

	collapseTrivialCalls(parent)

	// 3 trivial calls should NOT be collapsed (threshold is >5)
	if len(parent.Children) != 3 {
		t.Errorf("expected 3 children (no collapse), got %d", len(parent.Children))
	}
}

func TestBuildFromFiltered_ReturnsMode(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()

	// Mode "none" should omit return values
	result := BuildWithOptions(entries, cfg, 0, "/var/www/app/", &BuildOptions{
		ReturnsMode: "none",
		Collapse:    false,
	})
	repo := findNode(result.CallTree, `App\Repository\ReservationRepository->save`)
	if repo == nil {
		t.Fatal("could not find ReservationRepository->save")
	}
	if repo.ReturnValue != "" {
		t.Errorf("returns=none: expected empty return, got %q", repo.ReturnValue)
	}

	// Mode "type" should extract type
	result2 := BuildWithOptions(entries, cfg, 0, "/var/www/app/", &BuildOptions{
		ReturnsMode: "type",
		Collapse:    false,
	})
	repo2 := findNode(result2.CallTree, `App\Repository\ReservationRepository->save`)
	if repo2 == nil {
		t.Fatal("could not find ReservationRepository->save")
	}
	if repo2.ReturnValue != "bool" {
		t.Errorf("returns=type: expected 'bool' for TRUE, got %q", repo2.ReturnValue)
	}
}

func TestCollapseTrivialSubtree_Recursive(t *testing.T) {
	// 10 x (toDomain -> __construct), all <1ms → entire subtrees trivial → collapse
	parent := &CallNode{FunctionName: "parent"}
	for i := 0; i < 10; i++ {
		parent.Children = append(parent.Children, &CallNode{
			FunctionName: `App\Entity\Settings->toDomain`,
			MethodName:   "toDomain",
			DurationMs:   0.02,
			Children: []*CallNode{{
				FunctionName: `App\Domain\Settings->__construct`,
				MethodName:   "__construct",
				DurationMs:   0.01,
			}},
		})
	}

	collapseTrivialCalls(parent)

	if len(parent.Children) != 1 {
		t.Fatalf("expected 1 summary child after recursive collapse, got %d", len(parent.Children))
	}
	summary := parent.Children[0]
	if summary.CallCount != 10 {
		t.Errorf("expected CallCount=10, got %d", summary.CallCount)
	}
	// Collapsed names should cover both toDomain and __construct
	if len(summary.CollapsedCalls) < 2 {
		t.Errorf("expected collapsed names to include both methods, got %v", summary.CollapsedCalls)
	}
}

// --- Repetitive subtree collapse tests ---

func TestCollapseRepetitiveSubtrees(t *testing.T) {
	parent := &CallNode{FunctionName: "parent"}
	for i := 0; i < 20; i++ {
		parent.Children = append(parent.Children, &CallNode{
			FunctionName: `App\Connector\Wshop\WshopCustomerPayload::fromArray`,
			DurationMs:   float64(i + 1),
			Children: []*CallNode{
				{
					FunctionName: `App\Connector\Wshop\WshopCustomerAggregateMapper->map`,
					Children: []*CallNode{
						{FunctionName: `App\Connector\Wshop\WshopCustomerAggregateMapper->resolveFullName`},
						{FunctionName: `App\Connector\Wshop\WshopCustomerAggregateMapper->resolveInvoiceAddress`},
						{FunctionName: `App\Connector\Wshop\WshopCustomerAggregateMapper->resolveZipCode`},
					},
				},
				{FunctionName: `App\Customer\ReadModel\CustomerDetailReadModel->__construct`},
			},
		})
	}

	collapseRepetitiveSubtrees(parent)

	if len(parent.Children) != 1 {
		t.Fatalf("expected 1 representative, got %d", len(parent.Children))
	}
	rep := parent.Children[0]
	if rep.RepeatCount != 20 {
		t.Errorf("expected RepeatCount=20, got %d", rep.RepeatCount)
	}
	// Duration should be sum of all 20 (1+2+...+20 = 210)
	if rep.DurationMs != 210 {
		t.Errorf("expected DurationMs=210, got %f", rep.DurationMs)
	}
	// Children structure preserved from first occurrence
	if len(rep.Children) != 2 {
		t.Errorf("expected 2 children on representative, got %d", len(rep.Children))
	}
}

func TestCollapseRepetitive_MixedChildren(t *testing.T) {
	parent := &CallNode{FunctionName: "parent"}

	// 20 identical subtrees
	for i := 0; i < 20; i++ {
		parent.Children = append(parent.Children, &CallNode{
			FunctionName: `App\Mapper->map`,
			DurationMs:   1.0,
			Children:     []*CallNode{{FunctionName: `App\Entity->__construct`}},
		})
	}
	// 3 different children
	parent.Children = append(parent.Children,
		&CallNode{FunctionName: `App\Service\FavoriteService->check`, DurationMs: 5.0},
		&CallNode{FunctionName: `App\Service\NoteService->load`, DurationMs: 3.0},
		&CallNode{FunctionName: `App\Service\ReminderService->load`, DurationMs: 2.0},
	)

	collapseRepetitiveSubtrees(parent)

	// 1 representative (×20) + 3 different = 4
	if len(parent.Children) != 4 {
		t.Fatalf("expected 4 children, got %d", len(parent.Children))
	}
	if parent.Children[0].RepeatCount != 20 {
		t.Errorf("expected RepeatCount=20 on first child, got %d", parent.Children[0].RepeatCount)
	}
	if parent.Children[0].DurationMs != 20.0 {
		t.Errorf("expected DurationMs=20, got %f", parent.Children[0].DurationMs)
	}
	// The 3 unique nodes should have no RepeatCount
	for i := 1; i < 4; i++ {
		if parent.Children[i].RepeatCount != 0 {
			t.Errorf("child %d should not have RepeatCount, got %d", i, parent.Children[i].RepeatCount)
		}
	}
}

func TestCollapseRepetitive_TooFew(t *testing.T) {
	parent := &CallNode{FunctionName: "parent"}
	for i := 0; i < 2; i++ {
		parent.Children = append(parent.Children, &CallNode{
			FunctionName: `App\Mapper->map`,
			DurationMs:   1.0,
		})
	}

	collapseRepetitiveSubtrees(parent)

	// 2 is not >2, no collapse
	if len(parent.Children) != 2 {
		t.Fatalf("expected 2 children (no collapse), got %d", len(parent.Children))
	}
	for _, c := range parent.Children {
		if c.RepeatCount != 0 {
			t.Errorf("should not have RepeatCount, got %d", c.RepeatCount)
		}
	}
}

func TestCollapseRepetitive_NonConsecutive(t *testing.T) {
	parent := &CallNode{FunctionName: "parent"}
	// Interleave: mapper, logger, mapper, logger, mapper, logger, mapper
	for i := 0; i < 4; i++ {
		parent.Children = append(parent.Children, &CallNode{
			FunctionName: `App\Mapper->map`,
			DurationMs:   1.0,
			Children:     []*CallNode{{FunctionName: `App\Entity->__construct`}},
		})
		if i < 3 {
			parent.Children = append(parent.Children, &CallNode{
				FunctionName: `App\Logger->debug`,
				DurationMs:   0.1,
			})
		}
	}
	// 4 mapper + 3 logger = 7 children

	collapseRepetitiveSubtrees(parent)

	// mappers (4 > 2) → collapsed, loggers (3 > 2) → collapsed = 2
	if len(parent.Children) != 2 {
		t.Fatalf("expected 2 children after non-consecutive collapse, got %d", len(parent.Children))
	}

	var mapperRep, loggerRep *CallNode
	for _, c := range parent.Children {
		if c.FunctionName == `App\Mapper->map` {
			mapperRep = c
		}
		if c.FunctionName == `App\Logger->debug` {
			loggerRep = c
		}
	}
	if mapperRep == nil || mapperRep.RepeatCount != 4 {
		t.Errorf("expected mapper RepeatCount=4, got %v", mapperRep)
	}
	if loggerRep == nil || loggerRep.RepeatCount != 3 {
		t.Errorf("expected logger RepeatCount=3, got %v", loggerRep)
	}
}

func TestSubtreeSignature(t *testing.T) {
	// Two structurally identical trees with different params/durations
	tree1 := &CallNode{
		FunctionName: `App\Mapper->map`, DurationMs: 1.0, Params: []string{"foo"},
		Children: []*CallNode{
			{FunctionName: `App\Entity->__construct`, DurationMs: 0.1, ReturnValue: "Entity"},
		},
	}
	tree2 := &CallNode{
		FunctionName: `App\Mapper->map`, DurationMs: 99.0, Params: []string{"bar", "baz"},
		Children: []*CallNode{
			{FunctionName: `App\Entity->__construct`, DurationMs: 50.0, ReturnValue: "Other"},
		},
	}
	// Structurally different tree
	tree3 := &CallNode{
		FunctionName: `App\Mapper->map`,
		Children: []*CallNode{
			{FunctionName: `App\Entity->__construct`},
			{FunctionName: `App\Validator->validate`},
		},
	}

	sig1 := subtreeSignature(tree1)
	sig2 := subtreeSignature(tree2)
	sig3 := subtreeSignature(tree3)

	if sig1 != sig2 {
		t.Errorf("structurally identical trees should have same signature:\n  %s\n  %s", sig1, sig2)
	}
	if sig1 == sig3 {
		t.Error("structurally different trees should have different signatures")
	}
}

func TestIsTrivialSubtree(t *testing.T) {
	trivial := &CallNode{
		MethodName: "toDomain", DurationMs: 0.1,
		Children: []*CallNode{{MethodName: "__construct", DurationMs: 0.1}},
	}
	if !isTrivialSubtree(trivial) {
		t.Error("toDomain→__construct should be trivial")
	}

	withHTTP := &CallNode{
		MethodName: "toDomain", DurationMs: 0.1,
		Children: []*CallNode{{MethodName: "httpCall", DurationMs: 10}},
	}
	if isTrivialSubtree(withHTTP) {
		t.Error("toDomain with httpCall child should NOT be trivial")
	}

	deepHTTP := &CallNode{
		MethodName: "toDomain", DurationMs: 0.1,
		Children: []*CallNode{{
			MethodName: "__construct", DurationMs: 0.1,
			Children: []*CallNode{{MethodName: "httpCall", DurationMs: 5}},
		}},
	}
	if isTrivialSubtree(deepHTTP) {
		t.Error("trivial wrapper over deep httpCall should NOT be trivial (recursive)")
	}
}

// TestBuildFromFiltered_StreamPipeline_ExternalCalls reproduces the real
// parse/watch pipeline: stream-filtering entries with a StreamKeeper before
// building the tree. External calls (vendor calls made from app code) must
// survive the stream filter — this regressed when stream filtering was
// introduced, because plain ShouldKeep drops every vendor entry before the
// tree builder can record them.
func TestBuildFromFiltered_StreamPipeline_ExternalCalls(t *testing.T) {
	entries, err := parser.ParseFile(testFixturePath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	cfg := filter.NewDefaultConfig()
	keeper := cfg.NewStreamKeeper()

	var totalRaw int
	var kept []parser.TraceEntry
	keptFunctions := map[int]bool{}
	for _, e := range entries {
		if e.IsEntry {
			totalRaw++
			if keeper.Keep(e) {
				keptFunctions[e.FunctionNr] = true
				kept = append(kept, e)
			}
		} else if keptFunctions[e.FunctionNr] {
			kept = append(kept, e)
		}
	}

	result := BuildFromFiltered(kept, cfg, totalRaw, "/var/www/app/", nil)

	repo := findNode(result.CallTree, `App\Repository\ReservationRepository->save`)
	if repo == nil {
		t.Fatal("could not find ReservationRepository->save in tree")
	}
	want := map[string]bool{
		`Doctrine\ORM\EntityManagerInterface->persist`: false,
		`Doctrine\ORM\EntityManagerInterface->flush`:   false,
	}
	for _, ec := range repo.ExternalCalls {
		if _, ok := want[ec]; ok {
			want[ec] = true
		}
	}
	for fn, found := range want {
		if !found {
			t.Errorf("external call %s lost by stream filtering (got %v)", fn, repo.ExternalCalls)
		}
	}

	// The vendor nodes themselves must NOT appear as tree nodes
	if n := findNode(result.CallTree, `Doctrine\ORM\EntityManagerInterface->persist`); n != nil && !n.External {
		t.Error("excluded vendor call should be an external call, not a tree node")
	}
	// Grandchildren of excluded vendor calls must not be kept
	if findNode(result.CallTree, `Doctrine\ORM\UnitOfWork->scheduleForInsert`) != nil {
		t.Error("vendor call below an excluded vendor call should be dropped")
	}
}
