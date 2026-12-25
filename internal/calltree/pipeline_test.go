package calltree

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/drkilla/legacy-map/internal/filter"
)

const sandwichPath = "../../testdata/vendor-sandwich.xt"

func sandwichConfig(focus ...string) *filter.Config {
	cfg := filter.NewConfig(filter.DefaultExcludedNamespaces, []string{`App\`})
	if len(focus) > 0 {
		cfg = cfg.WithFocus(focus)
	}
	return cfg
}

func parseSandwich(t *testing.T, path string, cfg *filter.Config, opts *BuildOptions) *TraceResult {
	t.Helper()
	r, err := ParseTraceFile(path, cfg, "/app/", opts)
	if err != nil {
		t.Fatalf("ParseTraceFile: %v", err)
	}
	return r
}

func allNames(n *CallNode, out map[string]bool) map[string]bool {
	if out == nil {
		out = map[string]bool{}
	}
	if n == nil {
		return out
	}
	out[n.FunctionName] = true
	for _, c := range n.Children {
		allNames(c, out)
	}
	return out
}

func findFirst(n *CallNode, name string) *CallNode {
	if n == nil {
		return nil
	}
	if n.FunctionName == name {
		return n
	}
	for _, c := range n.Children {
		if f := findFirst(c, name); f != nil {
			return f
		}
	}
	return nil
}

func TestPipeline_AppCodeCalledThroughVendorIsKept(t *testing.T) {
	r := parseSandwich(t, sandwichPath, sandwichConfig(), &BuildOptions{ReturnsMode: "truncate", Collapse: false})
	names := allNames(r.CallTree, nil)
	for _, want := range []string{
		`App\OrderProcessing\LoyaltyPointsProcessor->process`,
		`App\OrderProcessing\LoyaltyPointsProcessor->computePoints`,
		`App\Entity\Order->setPaymentState`,
		`App\Entity\Order->setLoyaltyPoints`,
	} {
		if !names[want] {
			t.Errorf("app function %s is missing from the tree", want)
		}
	}
}

func TestPipeline_CallOrderIsPreserved(t *testing.T) {
	r := parseSandwich(t, sandwichPath, sandwichConfig(), &BuildOptions{ReturnsMode: "truncate", Collapse: true})
	removeItem := findFirst(r.CallTree, `App\Cart\CartService->removeItem`)
	if removeItem == nil {
		t.Fatal("CartService->removeItem missing")
	}
	var got []string
	for _, c := range removeItem.Children {
		label := c.FunctionName
		if c.External {
			label = "ext:" + label
		}
		got = append(got, label)
	}
	want := []string{
		`App\Cart\CartService->load`,
		`App\Entity\Order->removeItem`,
		`ext:Sylius\Component\Order\Processor\CompositeOrderProcessor->process`,
	}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("children of removeItem out of call order:\n got  %v\n want %v", got, want)
	}
	var inside []string
	for _, c := range removeItem.Children[2].Children {
		inside = append(inside, c.FunctionName)
	}
	wantInside := []string{
		`App\Entity\Order->getTotal`,
		`App\Entity\Order->getItems`,
		`App\Entity\Order->setPaymentState`,
		`App\OrderProcessing\LoyaltyPointsProcessor->process`,
	}
	if strings.Join(inside, " | ") != strings.Join(wantInside, " | ") {
		t.Fatalf("app calls made inside the vendor processor:\n got  %v\n want %v", inside, wantInside)
	}
}

func TestPipeline_FocusShowsVendorTargetWithValues(t *testing.T) {
	cfg := sandwichConfig(`Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor::process`)
	r := parseSandwich(t, sandwichPath, cfg, &BuildOptions{ReturnsMode: "truncate", Collapse: true})
	target := findFirst(r.CallTree, `Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor->process`)
	if target == nil {
		t.Fatal("focused vendor method is not in the tree")
	}
	if !target.Focus {
		t.Error("focused node should be flagged focus")
	}
	returns := map[string]string{}
	for _, c := range target.Children {
		returns[c.FunctionName] = c.ReturnValue
	}
	if got := returns[`App\Entity\Order->getTotal`]; got != "15660" {
		t.Errorf("getTotal return = %q, want 15660", got)
	}
	if got, ok := returns[`Doctrine\Common\Collections\ArrayCollection->count`]; !ok || got != "2" {
		t.Errorf("excluded vendor call inside the focus should be kept with its value, got %q (present=%v)", got, ok)
	}
	if _, ok := returns[`Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor->resolveState`]; !ok {
		t.Error("vendor call inside the focus should be kept")
	}
	if findFirst(target, `Doctrine\Common\Collections\ArrayCollection->getIterator`) == nil {
		t.Error("nested excluded call inside the focus should be kept")
	}
}

func TestPipeline_FilterReport(t *testing.T) {
	r := parseSandwich(t, sandwichPath, sandwichConfig(), &BuildOptions{ReturnsMode: "truncate", Collapse: true})
	rep := r.FilterReport
	if rep == nil {
		t.Fatal("expected a filter report")
	}
	if rep.RawCalls != 23 {
		t.Errorf("raw calls = %d, want 23", rep.RawCalls)
	}
	if rep.DroppedInternal != 1 {
		t.Errorf("dropped internal = %d, want 1 (intdiv)", rep.DroppedInternal)
	}
	if rep.DroppedExcluded < 2 {
		t.Errorf("dropped excluded = %d, want >= 2", rep.DroppedExcluded)
	}
	if rep.PromotedAppNodes < 4 {
		t.Errorf("promoted app nodes = %d, want >= 4", rep.PromotedAppNodes)
	}
	if rep.ReturnLines == 0 {
		t.Error("return lines should be counted")
	}
}

func TestPipeline_WarnsWhenTraceHasNoReturnValues(t *testing.T) {
	data, err := os.ReadFile(sandwichPath)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, l := range strings.Split(string(data), "\n") {
		if f := strings.Split(l, "\t"); len(f) > 2 && f[2] == "R" {
			continue
		}
		kept = append(kept, l)
	}
	path := filepath.Join(t.TempDir(), "noreturn.xt")
	os.WriteFile(path, []byte(strings.Join(kept, "\n")), 0644)

	r := parseSandwich(t, path, sandwichConfig(), nil)
	if !strings.Contains(strings.Join(r.Warnings, "\n"), "xdebug.collect_return=1") {
		t.Fatalf("expected a warning about collect_return, got %v", r.Warnings)
	}
}

func TestPipeline_SchemaVersion(t *testing.T) {
	r := parseSandwich(t, sandwichPath, sandwichConfig(), nil)
	if r.SchemaVersion != 2 {
		t.Fatalf("schema_version = %d, want 2", r.SchemaVersion)
	}
}

var fixtureSecrets = []string{"RFID-04A1B2C3D4E5F6", "04A1B2C3D4E5F6", "sk_live_", "e2e-fixture-not-a-secret", "pa55w0rd", "Jeanne Martin"}

func TestPipeline_MasksValuesByDefault(t *testing.T) {
	r := parseSandwich(t, "../../testdata/secrets.xt", sandwichConfig(), nil)
	out, _ := json.Marshal(r)
	for _, s := range fixtureSecrets {
		if strings.Contains(string(out), s) {
			t.Errorf("output leaks %q", s)
		}
	}
	identify := findFirst(r.CallTree, `App\Security\BadgeReader->identify`)
	if identify == nil || len(identify.Params) != 2 || identify.Params[0] != "string(19)" {
		t.Fatalf("expected string params masked to their type, got %+v", identify)
	}
	recalc := findFirst(r.CallTree, `App\Cart\CartService->recalculate`)
	if recalc == nil || len(recalc.Params) != 1 || recalc.Params[0] != "7" || recalc.ReturnValue != `object(App\Entity\Order)` {
		t.Fatalf("expected numbers visible and objects typed, got %+v", recalc)
	}
}

func TestPipeline_RevealOnlyInsideFocusAndStillRedactsPatterns(t *testing.T) {
	cfg := sandwichConfig(`App\Security\BadgeReader::identify`)
	r := parseSandwich(t, "../../testdata/secrets.xt", cfg, &BuildOptions{ReturnsMode: "value", Collapse: true, Reveal: true})
	out, _ := json.Marshal(r)
	for _, s := range []string{"04A1B2C3D4E5F6", "sk_live_", "e2e-fixture-not-a-secret", "pa55w0rd"} {
		if strings.Contains(string(out), s) {
			t.Errorf("revealed output still leaks %q", s)
		}
	}
	label := findFirst(r.CallTree, `App\Security\BadgeReader->holderLabel`)
	if label == nil || label.ReturnValue != "'awaiting_badge_check'" {
		t.Fatalf("strings inside the focus should be revealed, got %+v", label)
	}
	recalc := findFirst(r.CallTree, `App\Cart\CartService->recalculate`)
	if recalc == nil || recalc.ReturnValue != `object(App\Entity\Order)` {
		t.Fatalf("values outside the focus stay masked, got %+v", recalc)
	}
}

func TestPipeline_ReportsContainerRebuild(t *testing.T) {
	r := parseSandwich(t, "../../testdata/container-rebuild.xt", sandwichConfig(), nil)
	if r.ContainerRebuild == nil {
		t.Fatal("a trace containing ContainerBuilder->compile should be flagged")
	}
	if r.ContainerRebuild.Calls != 4 {
		t.Errorf("calls inside the compilation = %d, want 4", r.ContainerRebuild.Calls)
	}
	if !strings.Contains(strings.Join(r.Warnings, "\n"), "recompiled") {
		t.Errorf("expected a warning, got %v", r.Warnings)
	}
	clean := parseSandwich(t, sandwichPath, sandwichConfig(), nil)
	if clean.ContainerRebuild != nil {
		t.Error("no rebuild in the sandwich fixture")
	}
}
