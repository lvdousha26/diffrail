package outline

import (
	"slices"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/review"
)

func TestNeighboringImportsWithoutAFunctionHeader(t *testing.T) {
	f := review.StaticFile{Path: "router.go", Status: "M", Added: 3, Deleted: 1, Changes: []review.Change{
		{New: 5, Text: "\t\"cmp\"", Hunk: true},
		{Old: 9, Text: "\t\"maps\"", Hunk: true, Header: "import ("},
		{New: 14, Text: "\tapi \"example.org/api\"", Hunk: true},
		{New: 21, Text: "\treturn \"ok\"", Hunk: true, Header: "func state() string {"},
	}}
	r, s := openStatic(t, "patch", f)
	b := collectBlocks(t, r, "all", s.Files[0])
	if len(b) != 2 || len(b[0].Scope.Ranges()) != 3 || b[0].Detail.Added != 2 || b[0].Detail.Deleted != 1 ||
		b[1].Detail.New != 21 {
		t.Fatalf("unexpected import grouping: %+v", b)
	}
}

func TestNearbyEditsKeepHunkRangesAndRiskLocations(t *testing.T) {
	const header = "func edit(user User) {"
	snapshot := func(shift int) (*review.Repo, []Block) {
		f := review.StaticFile{Path: "edit.go", Status: "M", Added: 4, Deleted: 4}
		add := func(n int, method, old, next string) {
			f.Changes = append(f.Changes,
				review.Change{Old: n + shift, Hunk: true, Header: method, Text: old},
				review.Change{New: n + shift, Text: next})
		}
		add(10, header, "requireAuth()", "log()")
		add(17, header, "if !isAdmin(user) { return }", "requireAuth()")
		add(21, "func save(user User) {", "saveOld()", "saveNew()")
		add(60, "func save(user User) {", "done()", "finish()")
		r, s := openStatic(t, "patch", f)
		return r, collectBlocks(t, r, "all", s.Files[0])
	}
	r, blocks := snapshot(0)
	if len(blocks) != 3 || !strings.Contains(blocks[0].Item.Evidence, "\n@@\n") ||
		!slices.Equal(blocks[0].Scope.Ranges(), [][4]int{{10, 10, 10, 10}, {17, 17, 17, 17}}) {
		t.Fatalf("unexpected cuts: %+v", blocks)
	}
	_, shifted := snapshot(5)
	if len(shifted) != len(blocks) || blocks[0].Key != shifted[0].Key || shifted[0].Detail.New != 15 {
		t.Fatal("a pure location shift invalidated a joined block")
	}
	// Reintroducing a guard in another hunk must not cancel its removal.
	var risks RiskList
	for _, b := range blocks {
		risks.Add(b)
	}
	if risks.Total != 2 || risks.Items[0].Old != 10 || risks.Items[1].Old != 17 {
		t.Fatalf("incorrect risk offsets: %+v", risks)
	}
	p := pageAt(t, r, risks.Items[1].Scope, 0, 0)
	if p.Total != 2 || p.Lines[0].Old != 17 || p.Lines[1].New != 17 {
		t.Fatalf("risk navigation selected a different hunk: %+v", p)
	}
}

func TestSplitCodePreservesEveryLine(t *testing.T) {
	first := "func prepare() {\n" + strings.Repeat("    load()\n", 8) + "}\n"
	check := "    if !exists(item) {\n        handle(item)\n        report(item)\n    }\n"
	next := "func apply() {\n" + strings.Repeat(check, 9) + "}\n"
	r, s := openStatic(t, "patch", document(t, "rules.go", first+next))
	blocks := collectBlocks(t, r, "all", s.Files[0])
	if len(blocks) != 3 || !strings.HasPrefix(blocks[1].Item.Evidence, "+func apply()") ||
		!strings.HasPrefix(blocks[2].Item.Evidence, "+    if !exists") || !strings.Contains(blocks[2].Item.Label, "apply") {
		t.Fatalf("did not cut at the declaration and decision: %+v", blocks)
	}
	var reconstructed strings.Builder
	for _, b := range blocks {
		p := pageAt(t, r, b.Scope, 0, 0)
		if b.Detail.Added != p.Total || b.Detail.New != p.Lines[0].New {
			t.Fatalf("source and block positions disagree: %+v %+v", b.Detail, p)
		}
		for row := range strings.SplitSeq(b.Item.Evidence, "\n") {
			reconstructed.WriteString(strings.TrimPrefix(row, "+") + "\n")
		}
	}
	if reconstructed.String() != first+next {
		t.Fatal("lost or repeated code")
	}
}

func TestSplitCodeChecksBothSidesOfOriginalHunk(t *testing.T) {
	f := review.StaticFile{Path: "update.ts", Status: "M", Deleted: 32, Added: 32}
	for i := 1; i <= 32; i++ {
		f.Changes = append(f.Changes, review.Change{Old: i, Text: "if (!enabled) skip()", Hunk: i == 1})
	}
	f.Changes[0].Text = "requireAuth()"
	f.Changes[1].Text = "validateInput(body)"
	for i := 1; i <= 32; i++ {
		f.Changes = append(f.Changes, review.Change{New: i, Text: "if (!ready) skip()"})
	}
	f.Changes[63].Text = "requireAuth()"
	r, s := openStatic(t, "patch", f)
	blocks := collectBlocks(t, r, "all", s.Files[0])
	var risks RiskList
	for _, b := range blocks {
		risks.Add(b)
	}
	if len(blocks) < 2 || risks.Total != 1 || risks.Items[0].Old != 2 || risks.Items[0].Kind != "validation" {
		t.Fatalf("split hunk changed the original guard checks: %d blocks, %+v", len(blocks), risks)
	}
}
