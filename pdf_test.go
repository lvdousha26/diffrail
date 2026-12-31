package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/document"
	"github.com/lvdousha26/diffrail/internal/intake"
	"github.com/lvdousha26/diffrail/internal/testdocs"
)

func TestPDFPageEndpoint(t *testing.T) {
	const name = "sample.pdf"
	repo, err := intake.Open(t.Context(), intake.Input{Name: name, Files: []intake.Entry{{Path: name, Data: testdocs.PDF("First", "Third")}}})
	if errors.Is(err, document.ErrPDFUnavailable) {
		t.Skip("no pdftotext")
	}
	if err != nil {
		t.Fatal(err)
	}
	c := client(repo, true)
	file := c.imported(t, name, "document", 1, 0)[0]
	call := func(q pdfRequest, status int) document.PDFPage {
		t.Helper()
		body, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		w := c.send(t, c.request(t, "POST", "/api/pdf/page", string(body)), status)
		var p document.PDFPage
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if status != 200 && p.Image != "" {
			t.Fatal("page image leaked on error")
		}
		return p
	}
	q := pdfRequest{Path: name, Mode: "all", Revision: file.Revision}
	call(q, 400)
	q.Page = 4
	call(q, 400)
	q.Page = 1
	q.Line = 1
	call(q, 400)
	q.Page = 0
	q.Line = file.Lines + 1
	call(q, 400)
	q.Line = 1
	q.Path = "../paper.pdf"
	call(q, 409)
	q.Path = name
	q.Revision = "outdated"
	call(q, 409)
	q.Revision = file.Revision
	if _, err := repo.PDFPage(t.Context(), 1); errors.Is(err, document.ErrPreviewUnavailable) {
		call(q, 422)
		t.Skip("no local renderer")
	}
	p := call(q, 200)
	if p.Page != 1 || p.Pages != 3 || len(p.Boxes) != 1 || p.Boxes[0].Line != 1 || !strings.HasPrefix(p.Image, "data:image/png;base64,") {
		t.Fatalf("line 1 resolved to page %d/%d, boxes %v", p.Page, p.Pages, p.Boxes)
	}
	q.Line = file.Lines
	third := call(q, 200)
	if third.Page != 3 || third.Image == p.Image || len(third.Boxes) != 1 || repo.PDFPageForLine(third.Boxes[0].Line) != 3 {
		t.Fatal("last page lost or mismatched")
	}
	q.Line, q.Page = 0, 2
	if second := call(q, 200); second.Page != 2 || second.Boxes == nil || len(second.Boxes) != 0 {
		t.Fatal("blank page lost")
	}
}
