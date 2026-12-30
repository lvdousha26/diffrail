package outline

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/compare"
	"github.com/lvdousha26/diffrail/internal/review"
)

func document(t *testing.T, path, text string) review.StaticFile {
	t.Helper()
	f, err := compare.Text(t.Context(), path, nil, &text)
	if err != nil {
		t.Fatal(err)
	}
	return review.StaticFile(f)
}

func openStatic(t *testing.T, kind string, files ...review.StaticFile) (*review.Repo, Scope) {
	t.Helper()
	r, err := review.NewStatic("fixture", kind, files, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Scan(t.Context(), "all")
	if err != nil {
		t.Fatal(err)
	}
	return r, Scope{Files: s.Files}
}

func assertReading(t *testing.T, d Detail, lines int) {
	t.Helper()
	if !d.Reading || d.Old != 0 || d.Added != 0 || d.Deleted != 0 || d.Lines != lines {
		t.Fatalf("document counts: %+v, want %d lines", d, lines)
	}
}

func TestDocumentSections(t *testing.T) {
	f := document(t, "chapter.md", "\nfirst\n- original list\n+ original plus\nlast\r\nend")
	for i, header := range map[int]string{0: "Opening", 2: "List", 4: "Closing"} {
		f.Changes[i].Hunk, f.Changes[i].Header = true, header
	}
	r, s := openStatic(t, "document", f)
	p := prepare(t, r, s)
	blocks := collectBlocks(t, r, "all", s.Files[0])
	if len(p) != 3 || len(blocks) != 3 {
		t.Fatalf("sections: quick=%d full=%d", len(p), len(blocks))
	}
	items := p.Items()
	for i, want := range []string{"\nfirst", "- original list\n+ original plus", "last\nend"} {
		b := blocks[i]
		assertReading(t, b.Detail, 2)
		if b.Item.Evidence != want || !strings.Contains(b.Item.Label, f.Changes[2*i].Header) || strings.Contains(b.Item.Label, "+") {
			t.Fatalf("section %d: %+v", i, b.Item)
		}
		child, d := p.Combine([]int{i + 1})
		assertReading(t, d, 2)
		expected := [][4]int{{0, 0, 2*i + 1, 2*i + 2}}
		if !slices.Equal(child.Ranges(), expected) || !slices.Equal(b.Scope.Ranges(), expected) || d.New != 2*i+1 {
			t.Fatalf("incorrect section ranges: %v %v", child.Ranges(), b.Scope.Ranges())
		}
		if strings.Contains(items[i].Label, "+") || !strings.Contains(items[i].Evidence, fmt.Sprintf("L%d ", d.New)) ||
			!strings.Contains(items[i].Evidence, f.Changes[2*i].Header) {
			t.Fatalf("quick section %d: %+v", i, items[i])
		}
	}
	combined, d := p.Combine([]int{3, 1})
	assertReading(t, d, 4)
	page := pageAt(t, r, combined, 0, 0)
	if !strings.Contains(blocks[2].Item.Label, "CRLF") || !page.Lines[2].CRLF || !page.Lines[3].NoNewline ||
		!page.Reading || page.Status != "S" || page.PhysicalLines != 4 || page.Lines[0].Header != "Opening" ||
		page.Lines[2].Header != "Closing" || page.Lines[2].New != 5 {
		t.Fatalf("disjoint source: %+v", page)
	}
}

func TestDocumentPagingAndLongLines(t *testing.T) {
	const heading = "第一章"
	long := strings.Repeat("核对章节范围 ", 3000)
	f := document(t, "paper.txt", strings.Repeat("line\n", pageSize)+long)
	f.Changes[0].Header = heading
	r, s := openStatic(t, "document", f)
	page := pageAt(t, r, s, 0, 1)
	if page.PhysicalLines != pageSize+1 || page.Total <= page.PhysicalLines || page.Lines[0].Header != heading ||
		page.Lines[0].New != pageSize+1 || page.Lines[0].Hunk {
		t.Fatalf("physical lines %d, records %d", page.PhysicalLines, page.Total)
	}
	var text strings.Builder
	count := 0
	blocks := collectBlocks(t, r, "all", s.Files[0])
	for _, b := range blocks {
		count += b.Detail.Lines
		if !strings.Contains(b.Item.Label, heading) || strings.Contains(b.Item.Label+b.Item.Evidence, "+") ||
			!b.Detail.Reading || b.Detail.Added+b.Detail.Deleted != 0 {
			t.Fatalf("incorrect label: %s", b.Item.Label)
		}
		text.WriteString(b.Item.Evidence)
	}
	if count != pageSize+1 || text.String() != strings.Repeat("line\n", pageSize)+long {
		t.Fatalf("round trip: %d lines, %d bytes", count, text.Len())
	}
	p := prepare(t, r, s)
	for _, item := range p.Items() {
		if !strings.Contains(item.Evidence, heading) {
			t.Fatal("heading dropped during sampling")
		}
	}
}

func TestEmptyDocumentAndLiteralSigns(t *testing.T) {
	for _, text := range []string{"", "\n", "\n\n", "+existing line"} {
		f := document(t, "source.txt", text)
		r, s := openStatic(t, "document", f)
		block := collectBlocks(t, r, "all", s.Files[0])[0]
		p := prepare(t, r, s)
		_, d := p.Combine([]int{1})
		assertReading(t, d, f.Added)
		assertReading(t, block.Detail, f.Added)
		if block.Item.Evidence != strings.TrimSuffix(text, "\n") || strings.Contains(block.Item.Label, "+") ||
			strings.Contains(block.Item.Label, "empty document") != (text == "") || p.Items()[0].Partial {
			t.Fatalf("incorrect original: %q %+v", text, block.Item)
		}
		doc, err := Source(t.Context(), r, "all", block.Scope, 0, 0)
		if err != nil || !doc.Reading || doc.Total != f.Added || doc.PhysicalLines != f.Added {
			t.Fatalf("source: %+v, %v", doc, err)
		}
		if text != "" {
			diff, ds := openStatic(t, "compare", f)
			added := collectBlocks(t, diff, "all", ds.Files[0])[0]
			if added.Key == block.Key || added.Detail.Reading || added.Detail.Added != f.Added || !strings.HasPrefix(added.Item.Evidence, "+") {
				t.Fatal("document data reused as an addition")
			}
		}
	}
}

func TestReadingProjectAndSecrets(t *testing.T) {
	const marker = "do-not-include-this-value"
	input := []review.StaticFile{document(t, ".env", marker)}
	for i := range maxItems * 2 {
		input = append(input, document(t, fmt.Sprintf("part-%02d.md", i), "summary\nline\n"))
	}
	r, s := openStatic(t, "project", input...)
	p := prepare(t, r, s)
	ids := make([]int, len(p))
	for i, item := range p.Items() {
		ids[i] = item.ID
		if strings.Contains(item.Label+item.Evidence, marker) || strings.Contains(item.Label, ".env") || strings.Contains(item.Label, "+") {
			t.Fatal("unsafe project summary")
		}
	}
	child, d := p.Combine(ids)
	assertReading(t, d, 4*maxItems)
	if len(child.Files) != len(input)-1 || s.Files[0].Path != ".env" {
		t.Fatal("miscounted or modified input scope")
	}
	err := WalkBlocks(t.Context(), r, "all", s.Files[0], func(Block) error { t.Fatal("sensitive file emitted"); return nil })
	if !errors.Is(err, review.ErrNotText) {
		t.Fatal(err)
	}

	f := document(t, "manual.md", "-----BEGIN PRIVATE KEY-----\n"+strings.Repeat(marker+"\n", 1000)+"-----END PRIVATE KEY-----\nordinary\n")
	f.Changes[0].Header = "password=" + marker
	r, s = openStatic(t, "document", f)
	for _, item := range prepare(t, r, s).Items() {
		if strings.Contains(item.Label+item.Evidence, marker) {
			t.Fatal("quick mode leaked a credential")
		}
	}
	for _, block := range collectBlocks(t, r, "all", s.Files[0]) {
		if strings.Contains(block.Item.Label+block.Item.Evidence, marker) {
			t.Fatal("full mode leaked a credential")
		}
	}
	if pageAt(t, r, s, 0, 0).Lines[1].Text != marker {
		t.Fatal("redaction changed local text")
	}
}
