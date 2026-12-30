package outline

import (
	"slices"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/affinity"
	"github.com/lvdousha26/diffrail/internal/provider"
)

func TestRelatedItemsUseOnlyTheSample(t *testing.T) {
	r, scope := fixture(t, nil, map[string]string{
		"intro.md":    "CaptureInvoice()",
		"purchase.go": "package purchase\nledger.CaptureInvoice()\n",
		"store.go":    "func CaptureInvoice() {}",
	})
	// Navigation starts at the Markdown file, but the representative is Go.
	scope.Files[1].Added = 2
	broad, err := sampleFiles(t.Context(), r, "all", scope.Files[:2])
	if err != nil {
		t.Fatal(err)
	}
	p := append(Plan{broad}, prepare(t, r, Scope{Files: scope.Files[2:]})...)
	plain := p.Items()
	if !plain[0].Partial || !strings.Contains(plain[0].Evidence, "CaptureInvoice") || broad.detail.Path != "intro.md" {
		t.Fatal("fixture did not select the code sample")
	}
	want := slices.Clone(plain)
	want[0].Label += " [calls #2]"
	if got := p.RelatedItems(); !slices.Equal(got, want) || !slices.Equal(p.Items(), plain) {
		t.Fatalf("wrong sample or IDs: %+v", got)
	}

	// The unsent middle of a split excerpt and document code examples
	// cannot contribute relationships to the prompt.
	p[0].evidence = strings.Repeat("a ", sampleBytes/2) + "\n+2 ledger.CaptureInvoice()\n"
	p[0].tail = strings.Repeat("b ", sampleBytes/2)
	p = append(p, candidate{detail: Detail{Path: "paper.md"}, evidence: "L1 CaptureInvoice()", label: "Paper"})
	if strings.Contains(p.Items()[0].Evidence, "CaptureInvoice") || !slices.Equal(p.RelatedItems(), p.Items()) {
		t.Fatal("a hidden or non-code example affected grouping")
	}
}

func TestRelationHintsRespectLabelAndPacketLimits(t *testing.T) {
	parts := []affinity.Signals{
		affinity.Extract("checkout.go", "", "+CaptureInvoice()"),
		affinity.Extract("ledger.go", "", "+func CaptureInvoice() {}"),
	}
	const suffix = " [calls #2]"
	for _, test := range []struct {
		space, budget int
		want          string
	}{
		{len(suffix) - 1, len(suffix), ""},
		{len(suffix), len(suffix) - 1, ""},
		{len(suffix), len(suffix), suffix},
	} {
		label := strings.Repeat("x", maxLabel-test.space)
		items := []provider.Item{{ID: 1, Label: label}, {ID: 2, Label: "target"}}
		AddRelationHints(items, parts, test.budget)
		if items[0].Label != label+test.want || items[1].Label != "target" {
			t.Fatalf("unexpected hint at boundary: %+v", test)
		}
	}
}
