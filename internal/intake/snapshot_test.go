package intake

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/document"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/review"
	"github.com/lvdousha26/diffrail/internal/testdocs"
	"github.com/lvdousha26/diffrail/internal/unified"
)

func textInput(name, data string) Input {
	return Input{Name: name, Files: []Entry{{Path: name, Data: []byte(data)}}}
}

func openInputs(t *testing.T, inputs ...Input) (*review.Repo, review.Snapshot) {
	t.Helper()
	repo, err := Open(t.Context(), inputs...)
	if err != nil {
		t.Fatal(err)
	}
	s, err := repo.Scan(t.Context(), "all")
	if err != nil {
		t.Fatal(err)
	}
	return repo, s
}

func pageAt(t *testing.T, repo *review.Repo, file review.File, page int) outline.Page {
	t.Helper()
	p, err := outline.Source(t.Context(), repo, "all", outline.Scope{Files: []review.File{file}}, 0, page)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func readBlocks(t *testing.T, repo *review.Repo, file review.File) []outline.Block {
	t.Helper()
	var out []outline.Block
	err := outline.WalkBlocks(t.Context(), repo, "all", file, func(b outline.Block) error {
		out = append(out, b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenMarkdown(t *testing.T) {
	// A triple fence inside a four-character fence is part of the example.
	md := "\ufeff# 开始\r\n````md\n```\n# example\n```\n````\n" + strings.Repeat("body\n", 58) + "## 次节\n- 原文"
	repo, s := openInputs(t, textInput("报告.MD", md))
	if s.Kind != "document" || len(s.Files) != 1 {
		t.Fatalf("unexpected document: %+v", s)
	}
	f := s.Files[0]
	if !f.Reading || f.Status != "S" || f.Lines != 66 || f.Added+f.Deleted != 0 {
		t.Fatalf("document reported as a diff: %+v", f)
	}
	first, last := pageAt(t, repo, f, 0), pageAt(t, repo, f, 1)
	if !first.Reading || first.PhysicalLines != 66 || first.Pages != 2 || len(first.Lines) != 64 ||
		first.Lines[0].Text != "# 开始" || !first.Lines[0].CRLF || len(last.Lines) != 2 || last.Lines[0].New != 65 ||
		last.Lines[0].Header != "## 次节" || !last.Lines[1].NoNewline {
		t.Fatal("source pages lost physical line numbers, headings or line endings")
	}
	blocks := readBlocks(t, repo, f)
	if len(blocks) != 2 || blocks[0].Detail.Lines != 64 || blocks[1].Detail.New != 65 ||
		blocks[1].Item.Evidence != "## 次节\n- 原文" {
		t.Fatalf("unexpected Markdown section boundaries: %d blocks", len(blocks))
	}
}

func TestOpenSectionBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		starts     []int
	}{
		{"paper.tex", "\\chapter{A}\nbody\n\\section*{B}\ntext\n\\subsection{C}\n", []int{1, 3, 5}},
		{"module.ts", "export class A {}\n\nexport async function process() {}\n", []int{1, 3}},
		{"notes.txt", "第一节\n" + strings.Repeat("x", 3300) + "\n\nmore\n参考文献\n", []int{1, 4, 5}},
		{"guide.md", "# Intro\n~~~\n~~~ example\n## literal\n~~~~\n## End\n", []int{1, 6}},
		{"wide.md", strings.Repeat("x", 4095) + "# not a heading\n# Real heading\n", []int{1, 2}},
	} {
		repo, s := openInputs(t, textInput(tc.name, tc.body))
		var got []int
		for _, b := range readBlocks(t, repo, s.Files[0]) {
			got = append(got, b.Detail.New)
		}
		if !slices.Equal(got, tc.starts) {
			t.Errorf("%s: starts %v, want %v", tc.name, got, tc.starts)
		}
	}
}

func TestPaperHintOnlyForStandaloneText(t *testing.T) {
	const article = "## 摘要\n我们比较两种索引。\n## 研究方法\n分组对照。\n## 实验结果\n平均延迟下降。\n## 参考文献\n[1] Example"
	doc := textInput("notes.md", article)
	project := Input{Name: "notes", Folder: true, Files: doc.Files}
	for _, tc := range []struct {
		name string
		in   []Input
		want bool
	}{
		{"paper", []Input{doc}, true},
		{"fenced example", []Input{textInput("paper.md", "# Template\n~~~~md\n~~~\n"+article+"\n~~~~")}, false},
		{"project", []Input{project}, false},
		{"comparison", []Input{textInput("draft.md", "old"), doc}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, snapshot := openInputs(t, tc.in...)
			if snapshot.Paper != tc.want {
				t.Fatalf("paper suggestion = %v, want %v", snapshot.Paper, tc.want)
			}
		})
	}
}

func TestOpenPDFPages(t *testing.T) {
	pdf := testdocs.PDF("First", "Third")
	repo, err := Open(t.Context(), textInput("paper.PDF", string(pdf)))
	if errors.Is(err, document.ErrPDFUnavailable) {
		t.Skip("no local pdftotext")
	}
	if err != nil {
		t.Fatal(err)
	}
	s, err := repo.Scan(t.Context(), "all")
	if err != nil || len(s.Files) != 1 || s.Paper {
		t.Fatalf("PDF: %+v, %v", s, err)
	}
	blocks := readBlocks(t, repo, s.Files[0])
	if len(blocks) != 3 {
		t.Fatalf("got %d PDF blocks", len(blocks))
	}
	want := []string{"First", "", "Third"}
	for i, b := range blocks {
		if !strings.Contains(b.Item.Label, fmt.Sprintf("Page %d", i+1)) ||
			strings.TrimSpace(b.Item.Evidence) != want[i] {
			t.Errorf("page %d: %q %q", i+1, b.Item.Label, b.Item.Evidence)
		}
	}
}

func TestOpenProjectAndComparison(t *testing.T) {
	before := Input{Name: "original", Folder: true, Skipped: 2, Files: []Entry{
		{"unchanged.txt", []byte("same")}, {"x.md", []byte("old\n")}, {"gone.txt", nil}, {"unreadable.txt", []byte("before")},
	}}
	after := Input{Name: "updated", Folder: true, Skipped: 1, Files: []Entry{
		{"x.md", []byte("# changed\n")}, {"unchanged.txt", []byte("same")}, {"a.diff", []byte("ordinary text")},
		{"unreadable.txt", []byte{0}}, {"invalid.docx", nil}, {"invalid.pdf", nil}, {"src/.env", nil},
		{"lib/NODE_MODULES/a.js", nil}, {"icons/x.PNG", nil},
	}}
	_, s := openInputs(t, after)
	if s.Kind != "project" || s.Skipped != 7 || len(s.Files) != 3 || s.Files[0].Path != "a.diff" || !s.Files[0].Reading {
		t.Fatalf("project filters: %+v", s)
	}
	repo, s := openInputs(t, before, after)
	// Skip the entire unreadable pair instead of inventing a removal.
	if repo.Dir != "original → updated" || s.Kind != "compare" || s.Skipped != 9 || len(s.Files) != 3 {
		t.Fatalf("compare: %+v", s)
	}
	for i, want := range []string{"A a.diff", "D gone.txt", "M x.md"} {
		f := s.Files[i]
		if f.Reading || f.Status+" "+f.Path != want {
			t.Errorf("file %d: %+v", i, f)
		}
	}
	p := pageAt(t, repo, s.Files[2], 0)
	if len(p.Lines) != 2 || p.Lines[0].Text != "old" || p.Lines[1].Text != "# changed" || p.Lines[1].Hunk {
		t.Fatal("document heading split an ordinary diff")
	}
}

func TestOpenPatchOrText(t *testing.T) {
	patch := "--- a/a.go\n+++ b/a.go\n@@ -8 +8 @@\n-old\n+new\n"
	repo, s := openInputs(t, textInput("changes.DIFF", patch))
	if s.Kind != "patch" || len(s.Files) != 1 || s.Files[0].Path != "a.go" || s.Files[0].Reading {
		t.Fatalf("patch: %+v", s)
	}
	p := pageAt(t, repo, s.Files[0], 0)
	if len(p.Lines) != 2 || p.Lines[0].Old != 8 || p.Lines[1].New != 8 {
		t.Fatal("patch lost line positions")
	}
	// Two explicit files are compared as documents even if both names end in .patch.
	repo, s = openInputs(t, textInput("before.patch", "old\n"), textInput("after.patch", "new\n"))
	if s.Kind != "compare" || len(s.Files) != 1 || s.Files[0].OldPath != "before.patch" || s.Files[0].Path != "after.patch" {
		t.Fatal("lost file labels")
	}
	p = pageAt(t, repo, s.Files[0], 0)
	if len(p.Lines) != 2 || p.Lines[0].Text != "old" || p.Lines[1].Text != "new" {
		t.Fatal("reversed comparison")
	}
}

func TestOpenRejectsInvalidInput(t *testing.T) {
	check := func(want error, inputs ...Input) {
		t.Helper()
		if repo, err := Open(t.Context(), inputs...); repo != nil || !errors.Is(err, want) {
			t.Errorf("got %v, want no selection and %v", err, want)
		}
	}
	file := textInput("ok.txt", "ok")
	folder := Input{Name: "src", Folder: true}
	check(ErrInput)
	check(ErrInput, file, folder)
	check(ErrInput, file, file, file)
	check(ErrInput, Input{Name: "bad.txt", Files: file.Files})
	check(ErrPath, Input{Name: "dir/name", Folder: true})
	check(ErrPath, Input{Name: "src", Folder: true, Skipped: -1})
	check(ErrPath, Input{Name: "src", Folder: true, Files: []Entry{file.Files[0], file.Files[0]}})
	for _, name := range []string{"../file", "C:/root", "x\\y", "a/.git/config", "dir/\u202etxt", strings.Repeat("d/", 65) + "a", strings.Repeat("b", 4097)} {
		check(ErrPath, Input{Name: "src", Folder: true, Files: []Entry{{Path: name}}})
	}
	check(document.ErrNotText, textInput("file", "\x00"))
	check(document.ErrInvalidPDF, textInput("a.pdf", "text"))
	check(unified.ErrInvalid, textInput("bad.patch", "not a patch"))
	check(unified.ErrTooLarge, Input{Name: "src", Folder: true, Files: make([]Entry, unified.MaxFiles+1)})
	for i := range unified.MaxFiles {
		folder.Files = append(folder.Files, Entry{Path: fmt.Sprintf("f%d", i)})
	}
	// Each folder is admissible by itself, but the combined path set is not.
	check(unified.ErrTooLarge, folder, Input{Name: "dst", Folder: true, Files: file.Files})
	folder.Files = nil
	chunk := make([]byte, 1<<20)
	for i := 0; i <= unified.MaxBytes/len(chunk); i++ {
		folder.Files = append(folder.Files, Entry{Path: fmt.Sprintf("f%d", i), Data: chunk})
	}
	check(unified.ErrTooLarge, folder)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if repo, err := Open(ctx, file); repo != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
}

func TestExtractionBudgetCountsBothVersions(t *testing.T) {
	// Unchanged text still costs its full extracted size on both sides.
	e := Entry{"notes.md", []byte("字")}
	p := pair{before: &e, after: &e}
	budget := 2*len(e.Data) - 1
	if _, err := p.render(t.Context(), e.Path, "compare", &budget); !errors.Is(err, unified.ErrTooLarge) {
		t.Fatalf("extraction budget ignored: %v", err)
	}
}

func TestPDFSnapshotIdentity(t *testing.T) {
	input := textInput("paper.pdf", string(testdocs.ChartPDF("First", "Third", 10)))
	a, err := Open(t.Context(), input)
	if errors.Is(err, document.ErrPDFUnavailable) {
		t.Skip("no local pdftotext")
	}
	if err != nil {
		t.Fatal(err)
	}
	clear(input.Files[0].Data)
	b, _ := openInputs(t, textInput("paper.pdf", string(testdocs.ChartPDF("First", "Third", 90))))
	aState, aProbe, err := a.Refresh(t.Context(), "all", "")
	if err != nil {
		t.Fatal(err)
	}
	bState, bProbe, err := b.Refresh(t.Context(), "all", "")
	if err != nil {
		t.Fatal(err)
	}
	f := aState.Files[0]
	if aProbe == bProbe || f.Revision == bState.Files[0].Revision {
		t.Fatal("changed chart with identical text reused the previous identity")
	}
	if a.PDFPageForLine(0) != 0 || a.PDFPageForLine(1) != 1 || a.PDFPageForLine(f.Lines) != 3 || a.PDFPageForLine(f.Lines+1) != 0 {
		t.Fatal("invalid line to page mapping")
	}
	first, err := a.PDFPage(t.Context(), 1)
	if errors.Is(err, document.ErrPreviewUnavailable) {
		t.Skip("no local PDF renderer")
	}
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.PDFPage(t.Context(), 1)
	if err != nil || second != first {
		t.Fatalf("page was not cached: %v", err)
	}
	other, err := b.PDFPage(t.Context(), 1)
	if err != nil || other.Image == first.Image {
		t.Fatalf("raster did not reflect new chart: %v", err)
	}
	blank, err := a.PDFPage(t.Context(), 2)
	if err != nil || blank.Page != 2 || blank.Pages != 3 || len(blank.Boxes) != 0 || blank.Image == first.Image {
		t.Fatalf("blank page was not preserved: %v", err)
	}
}
