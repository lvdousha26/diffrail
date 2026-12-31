package document

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/testdocs"
)

func TestPoppler(t *testing.T) {
	if popplerPath("pdftotext") == "" {
		t.Skip("no trusted pdftotext on PATH")
	}
	for _, last := range []string{"Third", ""} {
		got, err := Extract(t.Context(), "-not-a-path.PDF", testdocs.PDF("First", last))
		pages := strings.Split(got, "\f")
		if err != nil || len(pages) != 3 || strings.TrimSpace(pages[0]) != "First" ||
			strings.TrimSpace(pages[1]) != "" || strings.TrimSpace(pages[2]) != last {
			t.Fatalf("pages = %q, %v", pages, err)
		}
	}
	checkError(t, "blank.pdf", testdocs.PDF("", ""), ErrNoText)
	checkError(t, "broken.pdf", []byte("%PDF-1.4\n%%EOF"), ErrInvalidPDF)
}

func TestPDFUnavailable(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	checkError(t, "broken.pdf", []byte("text"), ErrInvalidPDF)
	checkError(t, "valid.pdf", testdocs.PDF("First", "Third"), ErrPDFUnavailable)
	name := "pdftotext"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0700); err != nil {
		t.Fatal(err)
	}
	if popplerPath("pdftotext") != "" {
		t.Fatal("accepted current directory on absolute PATH")
	}
	t.Setenv("PATH", ".")
	if popplerPath("pdftotext") != "" {
		t.Fatal("accepted relative PATH")
	}
}

func TestPDFLimits(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := Extract(ctx, "paper.pdf", testdocs.PDF("First", "Third")); err != context.DeadlineExceeded {
		t.Errorf("deadline = %v", err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	out := pdfOutput{stop: stop, limit: MaxBytes}
	if _, err := out.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Write(make([]byte, MaxBytes)); err != ErrTooLarge ||
		!out.full || ctx.Err() == nil || out.text.Len() != 1 {
		t.Errorf("failed to cancel oversized output: %v", err)
	}
}
