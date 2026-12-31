package review

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/document"
)

// StaticFile is an already parsed patch. Paths are labels only. Patch is
// used for the preview and Changes for paging, source links and summaries.
type StaticFile struct {
	Path, OldPath, Status, Patch string
	Binary, Paper                bool
	Added, Deleted               int
	Changes                      []Change
	PDF                          []byte `json:"-"`
}

type staticSnapshot struct {
	Snapshot
	probe string
	data  []staticData
	pdf   *pdfSource
}

type staticData struct {
	patch   string
	changes []Change
}

// MaxPathBytes leaves room for JSON escaping in the 64 KiB file API.
const MaxPathBytes = 4096

// ValidStaticPath applies one set of rules on all platforms, even for
// display names such as aux.go that cannot be created on Windows.
func ValidStaticPath(path string) bool {
	unsafe := func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }
	if len(path) > MaxPathBytes || !fs.ValidPath(path) || strings.ContainsAny(path, `\:`) || strings.IndexFunc(path, unsafe) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		part = strings.TrimRight(part, " .")
		if part == "" || strings.EqualFold(part, ".git") || strings.EqualFold(part, "git~1") {
			return false
		}
	}
	return true
}

// NewStatic freezes the supplied records without opening the named paths.
// Strings are immutable, but the caller can reuse its input slices.
func NewStatic(name, kind string, inputs []StaticFile, skipped int) (*Repo, error) {
	switch kind {
	case "pr", "patch", "compare", "project", "document", "welcome":
	default:
		return nil, errors.New("invalid source kind")
	}
	if skipped < 0 || !validText(name) {
		return nil, errors.New("invalid source metadata")
	}
	reading := kind == "project" || kind == "document"
	s := &staticSnapshot{
		Snapshot: Snapshot{Kind: kind, Skipped: skipped, Files: make([]File, len(inputs))},
		data:     make([]staticData, len(inputs)),
	}
	s.Paper = kind == "document" && len(inputs) == 1 && inputs[0].Paper
	seen := make(map[string]bool, len(inputs))
	probe := sha256.New()
	fmt.Fprintf(probe, "%s\x00%s\x00%d\x00", name, kind, skipped)
	// Reuse one buffer so hashing a large patch never copies it to a
	// second byte slice. Each file gets a separate digest.
	h := sha256.New()
	w := bufio.NewWriter(h)
	for i, in := range inputs {
		if !ValidStaticPath(in.Path) || in.OldPath != "" && !ValidStaticPath(in.OldPath) || seen[in.Path] {
			return nil, errors.New("invalid or duplicate source path")
		}
		seen[in.Path] = true
		if in.Added < 0 || in.Deleted < 0 || !validText(in.Patch) {
			return nil, errors.New("invalid source file")
		}
		f := File{Path: in.Path, OldPath: in.OldPath, Status: in.Status, Added: in.Added, Deleted: in.Deleted,
			Binary: in.Binary, Reading: reading, hasStats: !in.Binary, scanMode: "all", staticIndex: i + 1}
		if reading {
			f.Status, f.Added, f.Deleted, f.Lines = "S", 0, 0, in.Added
		} else {
			if len(f.Status) != 1 || !strings.Contains("AMDRCTU?", f.Status) {
				return nil, errors.New("invalid source status")
			}
			f.header = staticModeHeader(in.Patch)
		}
		h.Reset()
		if len(in.PDF) > 0 {
			if kind != "document" || len(inputs) != 1 || !strings.HasSuffix(strings.ToLower(in.Path), ".pdf") ||
				len(in.PDF) > document.MaxBytes || len(in.Changes) == 0 {
				return nil, document.ErrInvalidPDF
			}
			// Same text with different charts must invalidate the file and
			// source fingerprints, even when the name is unchanged.
			s.pdf = &pdfSource{data: bytes.Clone(in.PDF), starts: []int{0}, slot: make(chan struct{}, 1)}
			h.Write(s.pdf.data)
		}
		fmt.Fprintf(w, "%s\x00%s\x00%s\x00%s\x00%t %d %d\x00", kind, f.Path, f.OldPath, f.Status, f.Binary, in.Added, in.Deleted)
		w.WriteString(in.Patch)
		changes := make([]Change, 0, len(in.Changes))
		for _, c := range in.Changes {
			if !validText(c.Text) || !validText(c.Header) || strings.Contains(c.Text, "\n") ||
				c.Old < 0 || c.New < 0 || (c.Old == 0) == (c.New == 0) || c.CRLF && c.NoNewline {
				return nil, errors.New("invalid source line")
			}
			if c.Continued && !continues(changes, c) {
				return nil, errors.New("invalid source continuation")
			}
			hashRecord(w, c)
			if s.pdf != nil && c.Text == "\f" && !c.Continued {
				s.pdf.starts = append(s.pdf.starts, len(changes))
			}
			changes = appendStaticLine(changes, c)
		}
		if err := w.Flush(); err != nil {
			return nil, err
		}
		f.Revision = hex.EncodeToString(h.Sum(nil)[:16])
		io.WriteString(probe, f.Revision)
		s.Files[i], s.data[i] = f, staticData{patch: in.Patch, changes: changes}
	}
	s.probe = hex.EncodeToString(probe.Sum(nil))
	return &Repo{Dir: name, Kind: kind, static: s}, nil
}

// Include the source map in the revision. A new section boundary can
// change navigation even when the preview text itself has not changed.
func hashRecord(w *bufio.Writer, c Change) {
	// Two decimal line numbers and four boolean flags fit in 64 bytes.
	if w.Available() < 64 {
		w.Flush()
	}
	b := strconv.AppendInt(append(w.AvailableBuffer(), 0), int64(c.Old), 10)
	b = strconv.AppendInt(append(b, ' '), int64(c.New), 10)
	for _, flag := range [...]bool{c.Hunk, c.Continued, c.CRLF, c.NoNewline} {
		b = strconv.AppendBool(append(b, ' '), flag)
	}
	w.Write(append(b, 0))
	w.WriteString(c.Header)
	w.WriteByte(0)
	w.WriteString(c.Text)
}

func validText(s string) bool {
	return utf8.ValidString(s) && strings.IndexByte(s, 0) < 0
}

func continues(changes []Change, c Change) bool {
	if len(changes) == 0 || c.Hunk || c.Header != "" {
		return false
	}
	prev := changes[len(changes)-1]
	return prev.New == c.New && prev.Old == c.Old && !prev.CRLF && !prev.NoNewline
}

// File.Modes reads Git's raw mode pair. Recreate just that prefix from
// the validated patch header, including mode-only changes and gitlinks.
func staticModeHeader(patch string) string {
	if !strings.HasPrefix(patch, "diff --git ") {
		return ""
	}
	var old, next string
	for line := range strings.SplitSeq(patch, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "@@ "), line == "GIT binary patch":
			return ""
		case strings.HasPrefix(line, "new file mode "):
			old, next = "000000", strings.TrimPrefix(line, "new file mode ")
		case strings.HasPrefix(line, "deleted file mode "):
			old, next = strings.TrimPrefix(line, "deleted file mode "), "000000"
		case strings.HasPrefix(line, "old mode "):
			old = strings.TrimPrefix(line, "old mode ")
		case strings.HasPrefix(line, "new mode "):
			next = strings.TrimPrefix(line, "new mode ")
		case strings.HasPrefix(line, "index "):
			_, old, _ = strings.Cut(strings.TrimPrefix(line, "index "), " ")
			next = old
		}
		if len(old) == 6 && len(next) == 6 {
			return ":" + old + " " + next
		}
	}
	return ""
}

// Imported patches already have fragment boundaries. Preserve them and
// split only whole lines supplied directly by other in-memory sources.
func appendStaticLine(dst []Change, c Change) []Change {
	for len(c.Text) > fragmentSize {
		n := fragmentBoundary(c.Text)
		part := c
		part.Text, part.NoNewline, part.CRLF = c.Text[:n], false, false
		dst = append(dst, part)
		c.Text, c.Continued, c.Hunk, c.Header = c.Text[n:], true, false, ""
	}
	return append(dst, c)
}

// Page starts index the existing source records, including blank pages.
// One cached raster per opened document also coalesces concurrent requests.
type pdfSource struct {
	data   []byte
	starts []int
	slot   chan struct{}
	last   *document.PDFPage
}

// PDFPageForLine returns a one-based physical page, or zero for a non-PDF
// source or an out-of-range line. A page break belongs to the following page.
func (r *Repo) PDFPageForLine(line int) int {
	s := r.static
	if s == nil || s.pdf == nil || line < 1 || line > s.Files[0].Lines {
		return 0
	}
	return sort.Search(len(s.pdf.starts), func(i int) bool {
		return s.data[0].changes[s.pdf.starts[i]].New > line
	})
}

func (r *Repo) PDFPage(ctx context.Context, page int) (*document.PDFPage, error) {
	if r.static == nil || r.static.pdf == nil || page < 1 || page > len(r.static.pdf.starts) {
		return nil, document.ErrPage
	}
	src := r.static.pdf
	select {
	case src.slot <- struct{}{}:
		defer func() { <-src.slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if src.last != nil && src.last.Page == page {
		return src.last, nil
	}
	changes := r.static.data[0].changes
	if page < len(src.starts) {
		changes = changes[:src.starts[page]]
	}
	changes = changes[src.starts[page-1]:]
	lines := make(map[int]string)
	// A very dense page still renders. Bound optional text alignment work.
	if len(changes) <= 4096 {
		for _, c := range changes {
			if c.Continued {
				delete(lines, c.New)
			} else if strings.TrimSpace(c.Text) != "" {
				lines[c.New] = c.Text
			}
		}
	}
	result, err := document.RenderPage(ctx, src.data, page, len(src.starts), lines)
	if err == nil {
		src.last = result
	}
	return result, err
}
