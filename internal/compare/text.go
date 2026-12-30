// Package compare builds a unified diff entirely in memory. Its paths are
// display names, never filesystem locations or command arguments.
package compare

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/unified"
)

// Text compares two UTF-8 documents. A nil pointer means a missing file,
// distinct from a present but empty file. Unchanged documents have no status.
func Text(ctx context.Context, path string, oldText, newText *string) (unified.File, error) {
	if err := ctx.Err(); err != nil {
		return unified.File{}, err
	}
	oldCount, err := countLines(oldText)
	if err != nil {
		return unified.File{}, err
	}
	// Avoid allocating two line indexes for identical documents, common
	// when comparing two directories.
	if oldText == newText || oldText != nil && newText != nil && *oldText == *newText {
		return unified.File{}, ctx.Err()
	}
	newCount, err := countLines(newText)
	if err != nil {
		return unified.File{}, err
	}
	if path == "" || len(path) > 128<<10 || !utf8.ValidString(path) {
		return unified.File{}, unified.ErrInvalid
	}
	p := patch{ctx: ctx}
	left, right := "a/"+path, "b/"+path
	if strings.ContainsAny(path, "\"\\\r\n\t") {
		left, right = strconv.Quote(left), strconv.Quote(right)
	}
	fmt.Fprintf(&p, "diff --git %s %s\n", left, right)
	switch {
	case oldText == nil:
		p.WriteString("new file mode 100644\n")
		left = "/dev/null"
	case newText == nil:
		p.WriteString("deleted file mode 100644\n")
		right = "/dev/null"
	}
	if oldCount+newCount > 0 {
		fmt.Fprintf(&p, "--- %s\n+++ %s\n", left, right)
		old, next := lines(oldText, oldCount), lines(newText, newCount)
		changes, err := edits(ctx, old, next)
		if err != nil {
			return unified.File{}, err
		}
		if err := p.hunks(old, next, changes); err != nil {
			return unified.File{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return unified.File{}, err
	}
	// Use the same path validation, line numbers, fragment splitting and
	// EOF semantics as imported patches.
	files, err := unified.Parse(p.Bytes())
	if err != nil {
		return unified.File{}, err
	}
	if len(files) != 1 || files[0].Path != path {
		return unified.File{}, unified.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return unified.File{}, err
	}
	return files[0], nil
}

func countLines(text *string) (int, error) {
	if text == nil || *text == "" {
		return 0, nil
	}
	s := *text
	if len(s) > unified.MaxBytes {
		return 0, unified.ErrTooLarge
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	if n > unified.MaxLines {
		return 0, unified.ErrTooLarge
	}
	if !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
		return 0, unified.ErrInvalid
	}
	return n, nil
}

func lines(text *string, n int) []string {
	if n == 0 {
		return nil
	}
	// Keep the delimiters in the comparison so EOF and CRLF changes count.
	return strings.SplitAfter(*text, "\n")[:n]
}

type patch struct {
	bytes.Buffer
	ctx context.Context
}

func lineRange(start, end int) string {
	switch end - start {
	case 0:
		return strconv.Itoa(start) + ",0"
	case 1:
		return strconv.Itoa(start + 1)
	default:
		return strconv.Itoa(start+1) + "," + strconv.Itoa(end-start)
	}
}

// Merge hunks whose three context lines on either side overlap or touch.
func (p *patch) hunks(old, next []string, changes []span) error {
	const contextLines = 3
	for len(changes) > 0 {
		n := 1
		for n < len(changes) && changes[n].a-changes[n-1].i <= 2*contextLines {
			n++
		}
		first, last := changes[0], changes[n-1]
		before, after := min(contextLines, first.a), min(contextLines, len(old)-last.i)
		i := first.a - before
		fmt.Fprintf(p, "@@ -%s +%s @@\n", lineRange(i, last.i+after), lineRange(first.b-before, last.j+after))
		for _, s := range changes[:n] {
			if err := p.rows(' ', old[i:s.a]); err != nil {
				return err
			}
			if err := p.rows('-', old[s.a:s.i]); err != nil {
				return err
			}
			if err := p.rows('+', next[s.b:s.j]); err != nil {
				return err
			}
			i = s.i
		}
		if err := p.rows(' ', old[i:i+after]); err != nil {
			return err
		}
		changes = changes[n:]
	}
	return nil
}

func (p *patch) rows(sign byte, lines []string) error {
	for _, line := range lines {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		extra := ""
		if !strings.HasSuffix(line, "\n") {
			extra = "\n\\ No newline at end of file\n"
		}
		if p.Len()+1+len(line)+len(extra) > unified.MaxBytes {
			return unified.ErrTooLarge
		}
		p.WriteByte(sign)
		p.WriteString(line)
		p.WriteString(extra)
	}
	return nil
}
