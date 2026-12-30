package review

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// StaticFile is an already parsed patch. Paths are labels only. Patch is
// used for the preview and Changes for paging, source links and summaries.
type StaticFile struct {
	Path, OldPath, Status, Patch string
	Binary                       bool
	Added, Deleted               int
	Changes                      []Change
}

type staticSnapshot struct {
	Snapshot
	probe string
	data  []staticData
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
