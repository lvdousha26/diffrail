package document

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/command"
)

// Refuse relative PATH entries, executables in the working directory (even
// if it is explicitly on PATH), and symlinks resolving into that directory.
func popplerPath(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(exe) {
		return ""
	}
	cwd, err := os.Stat(".")
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return ""
	}
	for _, candidate := range []string{exe, resolved} {
		dir, err := os.Stat(filepath.Dir(candidate))
		if err != nil || os.SameFile(dir, cwd) {
			return ""
		}
	}
	return resolved
}

func pdf(ctx context.Context, data []byte) (string, error) {
	if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
		return "", ErrInvalidPDF
	}
	exe := popplerPath("pdftotext")
	if exe == "" {
		return "", ErrPDFUnavailable
	}
	output, err := runPoppler(ctx, exe, data, MaxBytes, "-enc", "UTF-8", "-eol", "unix", "-", "-")
	if err != nil {
		return "", err
	}
	// Poppler emits a form feed after every page, including the last one.
	// Remove exactly one so a final blank page keeps its physical index.
	text := strings.TrimSuffix(output, "\f")
	if !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return "", ErrInvalidPDF
	}
	if strings.TrimSpace(text) == "" {
		return "", ErrNoText
	}
	return text, nil
}

func runPoppler(ctx context.Context, exe string, data []byte, limit int, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := pdfOutput{stop: cancel, limit: limit}
	cmd := exec.CommandContext(ctx, exe, args...)
	command.Hide(cmd)
	cmd.Dir = filepath.Dir(exe)
	cmd.WaitDelay = time.Second
	cmd.Stdin, cmd.Stdout = bytes.NewReader(data), &out
	// Leave stderr disconnected. It can include details from the document.
	err := cmd.Run()
	if out.full {
		return "", ErrTooLarge
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", ErrInvalidPDF
	}
	return out.text.String(), nil
}

type pdfOutput struct {
	text  strings.Builder
	limit int
	stop  context.CancelFunc
	full  bool
}

func (w *pdfOutput) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.text.Len() {
		w.full = true
		w.stop()
		return 0, ErrTooLarge
	}
	return w.text.Write(p)
}
