package dealcard

import (
	"strings"
	"testing"
)

func TestDealCardParsesArbitraryUserOptionsAndPersistsToDisk(t *testing.T) {
	dir := t.TempDir()
	eng := NewEngine("https://pactdesk.example.com", "agent1qdealcardtest")
	eng.SetStorageDir(dir)

	// 1. Versus prompt from a Startup / SaaS builder (must NOT return hardcoded crypto options!)
	c1 := eng.Build(Request{
		Prompt: "Compare Stripe vs Paddle vs LemonSqueezy for global SaaS billing on a $18,000 budget.",
	})
	if c1.Budget != 18000 {
		t.Fatalf("expected budget=18000 parsed from prompt, got %v", c1.Budget)
	}
	if len(c1.ScoredOptions) != 3 {
		t.Fatalf("expected 3 parsed options, got %d: %+v", len(c1.ScoredOptions), c1.ScoredOptions)
	}
	var names []string
	for _, o := range c1.ScoredOptions {
		names = append(names, o.Name)
	}
	joined := strings.Join(names, " | ")
	for _, expected := range []string{"Stripe", "Paddle", "LemonSqueezy"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("expected parsed option %q in %q", expected, joined)
		}
	}

	// 2. Verify disk persistence across a fresh Engine restart!
	reloadedEng := NewEngine("https://pactdesk.example.com", "agent1qdealcardtest")
	reloadedEng.SetStorageDir(dir)
	loaded, ok := reloadedEng.Get(c1.ID)
	if !ok || loaded.RecommendedOption != c1.RecommendedOption {
		t.Fatalf("expected card %s to reload from disk across restart, ok=%v", c1.ID, ok)
	}

	// 3. Parenthetical list from a Travel / Open Track builder
	c2 := eng.Build(Request{
		Prompt: "Build a visual decision card comparing three winter destinations (Tokyo, Lisbon, Banff) for a $4,500 trip.",
	})
	if c2.Budget != 4500 || len(c2.ScoredOptions) != 3 {
		t.Fatalf("unexpected travel card parse: budget=%v opts=%+v", c2.Budget, c2.ScoredOptions)
	}
	svg := RenderSVG(c2)
	if !strings.Contains(svg, "Tokyo") || strings.Contains(svg, "\u2014") {
		t.Fatalf("expected Tokyo and zero em dashes in SVG")
	}
}
