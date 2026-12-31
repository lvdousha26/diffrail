package outline

import (
	"strings"
	"testing"
)

func TestPaperCarriesHeadingsAcrossPagesAndSkippedSpans(t *testing.T) {
	const body = "Methods\nWe evaluate\n\f\nonly French.\nResults\nThe score is 73.\nLimitations\nOne language."
	f := document(t, "study.txt", body)
	f.Changes[2].Hunk, f.Changes[2].Header = true, "Page 2"
	r, scope := openStatic(t, "document", f)
	var blocks []Block
	if err := WalkPaperBlocks(t.Context(), r, "all", scope.Files[0], func(b Block) error {
		blocks = append(blocks, b)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 3 || blocks[0].Detail.Lines != 4 || blocks[1].Detail.New != 5 ||
		!strings.Contains(blocks[0].Item.Evidence, "only French.") || !strings.Contains(blocks[2].Item.Label, "limit") {
		t.Fatalf("incorrect section boundaries: %+v", blocks)
	}
	// Neither a skipped heading nor the text between the spans is an
	// independent input. The second excerpt still needs its own section.
	scope.spans = []span{{start: 0, end: 2}, {start: 5, end: 6}}
	plan, err := PreparePaper(t.Context(), r, "all", scope)
	if err != nil || len(plan) != 2 {
		t.Fatalf("paper plan: %v %+v", err, plan)
	}
	second := plan.PaperItems()[1].Evidence
	if !strings.Contains(second, "evidence · Results") || strings.Contains(second, "Methods") || strings.Contains(second, "French") {
		t.Fatalf("wrong section context: %s", second)
	}
}
