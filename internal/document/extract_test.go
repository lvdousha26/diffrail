package document

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	const text = "章节\r\n  indented\n\n"
	for _, name := range []string{"note.txt", "paper.MD", "main.tex", "file.cpp", "README"} {
		got, err := Extract(t.Context(), name, []byte("\ufeff"+text))
		if err != nil || got != text {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if got, err := Extract(t.Context(), "empty.md", nil); err != nil || got != "" {
		t.Errorf("empty file = %q, %v", got, err)
	}
	for _, bad := range []string{"binary\x00", "\xff\xfe", "\xf0\x90"} {
		checkError(t, "note.txt", []byte(bad), ErrNotText)
	}
	checkError(t, "note.txt", make([]byte, MaxBytes+1), ErrTooLarge)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := Extract(ctx, "paper.pdf", nil); got != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled = %q, %v", got, err)
	}
}

func checkError(t *testing.T, name string, data []byte, want error) {
	t.Helper()
	if got, err := Extract(t.Context(), name, data); got != "" || !errors.Is(err, want) {
		t.Errorf("%s: got %d bytes, %v, want no bytes, %v", name, len(got), err, want)
	}
}

// Each pair is an in-memory ZIP entry name and its contents.
func archive(t *testing.T, pairs ...string) []byte {
	t.Helper()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for i := 0; i < len(pairs); i += 2 {
		w, err := z.Create(pairs[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(pairs[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

const (
	mainPart  = "word/document.xml"
	stylePart = "word/styles.xml"
	wordNS    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	docStart  = `<w:document xmlns:w="` + wordNS + `"><w:body>`
	docEnd    = `</w:body></w:document>`
)

func TestDOCX(t *testing.T) {
	const styles = `<w:styles xmlns:w="` + wordNS + `">
	  <w:style w:type="paragraph" w:styleId="s1"><w:name w:val="heading 1"/></w:style>
	  <w:style w:type="paragraph" w:styleId="s2"><w:name w:val="Custom"/><w:pPr><w:outlineLvl w:val="1"/></w:pPr></w:style>
	</w:styles>`
	const body = docStart + `
	  <w:p><w:pPr><w:pStyle w:val="s1"/></w:pPr><w:r><w:t>概</w:t></w:r><w:r><w:t>述</w:t></w:r></w:p>
	  <w:p><w:pPr><w:pStyle w:val="s2"/></w:pPr><w:r><w:t>方法</w:t></w:r></w:p>
	  <w:p><w:pPr><w:tabs><w:tab/></w:tabs></w:pPr><w:r><w:t xml:space="preserve">  A &amp; B</w:t>
	  <w:tab/><w:t>C</w:t><w:br/><w:t>line</w:t><w:instrText>EXTERNAL</w:instrText></w:r>
	  <w:del><w:r><w:t>old</w:t></w:r></w:del><w:ins><w:r><w:t> new</w:t></w:r></w:ins>
	  <a:r xmlns:a="urn:drawing"><a:t>hidden</a:t></a:r></w:p>
	  <w:p/><w:p><w:pPr><w:pStyle w:val="Heading3"/></w:pPr><w:r><w:t>Results</w:t></w:r></w:p>
	  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>left</w:t></w:r></w:p></w:tc>
	  <w:tc><w:p><w:r><w:t>right</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
	  <w:p><w:pPr><w:outlineLvl w:val="3"/></w:pPr><w:r><w:t>Notes</w:t></w:r></w:p>` + docEnd
	data := archive(t, mainPart, "\ufeff"+body, stylePart, styles, "word/footer1.xml", "ignored")
	got, err := Extract(t.Context(), "paper.DOCX", data)
	const want = "# 概述\n## 方法\n  A & B\tC\nline new\n\n### Results\nleft\tright\n#### Notes"
	if err != nil || got != want {
		t.Fatalf("DOCX = %q, %v, want %q", got, err, want)
	}
}

func TestRejectMalformedDOCX(t *testing.T) {
	const doc = docStart + docEnd
	for _, invalid := range [][]byte{
		[]byte("plain text"),
		archive(t, "../"+mainPart, doc),
		archive(t, mainPart, doc, mainPart, doc),
		archive(t, mainPart, doc, stylePart, "<invalid/>"),
		archive(t, mainPart, docStart+"<w:p>"),
		archive(t, mainPart, "<document/>"),
		archive(t, mainPart, doc+doc),
		archive(t, mainPart, docStart+"<w:body/>"+docEnd),
		archive(t, mainPart, "<!DOCTYPE document>"+doc),
		archive(t, mainPart, docStart+strings.Repeat("<w:t>", 150)+strings.Repeat("</w:t>", 150)+docEnd),
	} {
		checkError(t, "bad.docx", invalid, ErrInvalidDOCX)
	}
}

func TestDOCXExpandedLimit(t *testing.T) {
	data := archive(t, mainPart, docStart+docEnd, stylePart, strings.Repeat(" ", MaxBytes))
	if len(data) >= MaxBytes {
		t.Fatal("fixture must fit the compressed input limit")
	}
	checkError(t, "large.docx", data, ErrTooLarge)
}
