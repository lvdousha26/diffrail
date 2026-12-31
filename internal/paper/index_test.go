package paper

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/compare"
	"github.com/lvdousha26/diffrail/internal/review"
)

func fixture(t *testing.T, lines ...string) (*review.Repo, review.File) {
	t.Helper()
	text := strings.Join(lines, "\n")
	doc, err := compare.Text(t.Context(), "paper.txt", nil, &text)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := review.NewStatic("fixture", "document", []review.StaticFile{review.StaticFile(doc)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := repo.Scan(t.Context(), "all")
	if err != nil {
		t.Fatal(err)
	}
	return repo, snap.Files[0]
}

func index(t *testing.T, lines ...string) *Index {
	t.Helper()
	repo, file := fixture(t, lines...)
	idx, err := Build(t.Context(), repo, "all", file)
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

func TestHeading(t *testing.T) {
	for _, tc := range []struct{ text, title, role string }{
		{"### 1. Introduction", "1. Introduction", "claim"},
		{"第3章 研究方法", "第3章 研究方法", "method"},
		{"3.2 实验结果", "3.2 实验结果", "evidence"},
		{"A.1 Ablation Study", "A.1 Ablation Study", "evidence"},
		{"Appendix C. Failure Cases", "Appendix C. Failure Cases", "limit"},
		{"IV. Limitations", "IV. Limitations", "limit"},
		{"**摘要**", "摘要", "claim"},
		{"References", "References", ""},
		{`\section*{Architecture}\label{sec:model}`, "Architecture", "method"},
		{`\begin{abstract}`, "abstract", "claim"},
		{"We see in Results that accuracy rises.", "", ""},
		{"13.2 12.3 13.3 0.34", "", ""},
		{"\f", "", ""},
		{"Figure 2: Dataset design", "", ""},
	} {
		title, role := Heading(tc.text)
		if title != tc.title || role != tc.role {
			t.Errorf("Heading(%q) = %q, %q", tc.text, title, role)
		}
	}
}

func TestCrossChapterReferences(t *testing.T) {
	idx := index(t, "Abstract", "See Fig. 2 and Table 2.", "\f", "图2显示模型结构。", "## Methods", "Figure 2: Model overview",
		"Results", "Table 2 shows accuracy.", "表2：模型准确率", "方法\t准确率", "A\t97.1%", "B\t93.4%", "C\t92.3%")
	if idx.Section(4) != "Abstract" || idx.Role(4) != "claim" || idx.Role(6) != "method" || idx.Role(8) != "evidence" {
		t.Fatalf("headings: %+v", idx.sections)
	}
	both := idx.Find(2, 2)
	if len(both) < 2 || both[0].Line != 6 || both[1].Line != 9 || !both[0].Caption || !both[1].Caption {
		t.Fatalf("references: %+v", both)
	}
	fig := idx.Find(6, 6)
	if len(fig) != 3 || fig[1].Caption || fig[1].Line != 2 || fig[2].Line != 4 {
		t.Fatalf("reverse: %+v", fig)
	}
	table := idx.Find(11, 11)
	if len(table) != 3 || table[0].Line != 9 || table[0].End != 12 || !strings.Contains(table[0].Text, "97.1%") || table[2].Line != 8 {
		t.Fatalf("table: %+v", table)
	}
	if idx.Find(13, 13) != nil || idx.Find(5, 2) != nil || idx.Find(-1, 99) != nil {
		t.Fatal("unexpected extra matches")
	}
}

func TestLaTeX(t *testing.T) {
	idx := index(t, `See Figure~\ref{fig:model} and \autoref{tab:main}.`,
		`\begin{figure*}[t]`, `\caption{Inference model}`, `\label{fig:model}`, `\end{figure*}`,
		`\begin{table}`, `\caption[Short]{Main results}\label{tab:main}`, `\end{table}`)
	hits := idx.Find(1, 1)
	if len(hits) < 2 || hits[0].Line != 3 || hits[0].Text != "Inference model" || hits[1].Line != 7 || hits[1].Text != "Main results" {
		t.Fatalf("%+v", hits)
	}
}

func TestExtractedCaptionAndTableRows(t *testing.T) {
	idx := index(t, "See Fig. 1 and Table IV.", "Figure 1:", "Baseline comparison",
		"Table IV. Accuracy", "ModelA 72.1%", "ModelB 82.8%", "5 Limitations")
	hits := idx.Find(1, 1)
	if len(hits) < 2 || hits[0].End != 3 || !strings.Contains(hits[0].Text, "comparison") ||
		hits[1].End != 6 || !strings.Contains(hits[1].Text, "82.8%") {
		t.Fatalf("split captions or table rows: %+v", hits)
	}
}

func TestNumberNormalization(t *testing.T) {
	ids := FigureIDs("Figure 2b and 图2, Table 2\nFig. S3 Tab. IV 表 1.2\n" + `\label{sec:x} \ref{fig:Y} \label{tab:z}`)
	if !slices.Equal(ids, []string{"Fig. 2", "Table 2", "Fig. S3", "Table IV", "Table 1.2", "fig:Y", "tab:z"}) {
		t.Fatalf("ids: %q", ids)
	}
	if ids := FigureIDs("stable 2 Table Inside Fig. 12345 tabular 1 configuration 1"); len(ids) != 0 {
		t.Fatalf("spurious: %q", ids)
	}
}

func TestAmbiguousOrMissing(t *testing.T) {
	idx := index(t, "See Fig. 1 and Fig. 3.", "Figure 1: First", "Figure 1: Conflicting number", "```text", "Methods", "Fig. 3: example", "```")
	if len(idx.Find(1, 1)) != 0 || idx.Section(7) != "" {
		t.Fatal("unreliable link")
	}
	if hits := idx.Find(2, 2); len(hits) != 1 || hits[0].Line != 2 {
		t.Fatalf("local caption unavailable: %+v", hits)
	}
}

func TestBoundsAndRecordOffsets(t *testing.T) {
	lines := []string{strings.Repeat("a", 8200), "Fig. 1: " + strings.Repeat("测", 300)}
	for i := 2; i < 100; i++ {
		lines = append(lines, fmt.Sprintf("Fig. %d: result", i))
	}
	idx := index(t, lines...)
	if idx.Record(1) != 0 || idx.Record(2) != 3 || idx.Record(3) != 4 {
		t.Fatalf("unexpected offsets %v", idx.continued)
	}
	hits := idx.Find(1, 100)
	if len(hits) != maxHits || !utf8.ValidString(hits[0].Text) || utf8.RuneCountInString(hits[0].Text) > 240 {
		t.Fatalf("unbounded %+v", hits)
	}
}

func TestWalkErrors(t *testing.T) {
	r, f := fixture(t, "Abstract", "see Fig. 1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if idx, err := Build(ctx, r, "all", f); idx != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v %v", idx, err)
	}
	f.Revision += "x"
	if idx, err := Build(t.Context(), r, "all", f); idx != nil || !errors.Is(err, review.ErrStale) {
		t.Fatalf("stale: %v %v", idx, err)
	}
}
