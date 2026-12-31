package document

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/testdocs"
)

func TestPDFBoxMatch(t *testing.T) {
	const template = `<html><body><doc><page width="100" height="200"><flow><block>
	<line xMin="10" yMin="20" xMax="40" yMax="40"><word>Hello</word><word>&amp;</word><word>world</word></line>
	<line xMin="10" yMin="40" xMax="40" yMax="60"><word>Repeated</word></line>
	<line xMin="10" yMin="60" xMax="40" yMax="80"><word>Repeated</word></line>
	<line xMin="10" yMin="80" xMax="40" yMax="100"><word>Ambiguous</word></line>
	<line xMin="10" yMin="60" xMax="120" yMax="80"><word>Overflow</word></line>
	</block></flow></page></doc></body></html>`
	lines := map[int]string{12: "Repeated", 13: "Hello  & world", 14: "Ambiguous", 15: "Ambiguous", 16: "Overflow"}
	if got := matchBoxes(template, lines, 800, 1600); len(got) != 1 || got[0] != (PDFBox{Line: 13, X: 0.1, Y: 0.1, W: 0.3, H: 0.1}) {
		t.Fatalf("matches %v", got)
	}
	if len(matchBoxes(template, lines, 1600, 800)) != 0 || len(matchBoxes("<html>", lines, 800, 1600)) != 0 {
		t.Fatal("uncertain geometry should not produce highlights")
	}
}

func TestRenderPageFallback(t *testing.T) {
	data := testdocs.PDF("First", "Third")
	t.Setenv("PATH", t.TempDir())
	if _, err := RenderPage(t.Context(), data, 1, 3, nil); !errors.Is(err, ErrPreviewUnavailable) {
		t.Fatalf("unexpected missing renderer error: %v", err)
	}
}

func TestRenderPDFPage(t *testing.T) {
	data := testdocs.PDF("First", "Third")
	if popplerPath("pdftotext") == "" || popplerPath("pdftocairo") == "" && popplerPath("pdftoppm") == "" {
		t.Skip("no local Poppler tools")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := RenderPage(ctx, data, 1, 3, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	p, err := RenderPage(t.Context(), data, 3, 3, map[int]string{9: "Third"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Page != 3 || p.Pages != 3 || !strings.HasPrefix(p.Image, "data:image/png;base64,iVBORw0KGgo") ||
		len(p.Boxes) != 1 || p.Boxes[0].Line != 9 || p.Boxes[0].X != 0.05 || p.Boxes[0].Y < 0.40 || p.Boxes[0].Y > 0.5 {
		t.Fatalf("unexpected result: page %d/%d, boxes %+v", p.Page, p.Pages, p.Boxes)
	}
}
