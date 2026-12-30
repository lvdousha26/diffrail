// Package document extracts local, readable text without opening paths from
// document names or following links embedded in a document.
package document

import (
	"bytes"
	"context"
	"errors"
	"path"
	"strings"
	"unicode/utf8"
)

// MaxBytes bounds input, extracted text and the DOCX XML parts we read.
const MaxBytes = 32 << 20

var (
	ErrTooLarge       = errors.New("document exceeds the 32 MiB limit")
	ErrNotText        = errors.New("expected UTF-8 text without NUL bytes")
	ErrInvalidDOCX    = errors.New("invalid or unsupported DOCX document")
	ErrPDFUnavailable = errors.New("PDF extraction requires pdftotext (Poppler) on PATH")
	ErrInvalidPDF     = errors.New("cannot read this PDF (invalid or encrypted)")
	ErrNoText         = errors.New("no readable text in PDF (scanned pages require OCR)")
)

// Extract preserves line endings in UTF-8 text and strips its initial BOM.
// DOCX headings use Markdown syntax. A form feed separates physical PDF
// pages, including blank pages. The name is only a format hint.
func Extract(ctx context.Context, name string, data []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(data) > MaxBytes {
		return "", ErrTooLarge
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".docx":
		return docx(ctx, data)
	case ".pdf":
		return pdf(ctx, data)
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", ErrNotText
	}
	return string(bytes.TrimPrefix(data, []byte("\ufeff"))), nil
}
