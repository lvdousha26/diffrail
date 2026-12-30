package unified

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/review"
)

var hunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@(?: |$)`)

type side struct {
	start, left, end int
	eof              bool
}

func (s *side) begin(line, count string) bool {
	if count == "" {
		count = "1"
	}
	first, err1 := strconv.ParseUint(line, 10, 31)
	n, err2 := strconv.ParseUint(count, 10, 31)
	if err1 != nil || err2 != nil || n > MaxLines || first+n > 1<<31-1 {
		return false
	}
	// An empty range names the line before the insertion/deletion.
	offset := int(first)
	if n > 0 {
		offset--
	}
	if offset < s.end || s.eof && n > 0 {
		return false
	}
	s.start, s.left, s.end = int(first), int(n), offset+int(n)
	return true
}

func (s *side) consume(last bool) bool {
	if s.left == 0 || s.eof {
		return false
	}
	s.start++
	s.left--
	s.eof = last
	return true
}

func (p *parser) hunks(f *File) error {
	var old, next side
	for strings.HasPrefix(p.rest, "@@ ") {
		line := p.take()
		m := hunkHeader.FindStringSubmatch(line)
		if m == nil || !old.begin(m[1], m[2]) || !next.begin(m[3], m[4]) ||
			f.Status == "A" && old.left != 0 || f.Status == "D" && next.left != 0 {
			return p.bad("invalid or overlapping hunk ranges")
		}
		header := strings.TrimSpace(line[len(m[0]):])
		header = header[:boundary(header, 256)]
		first, changed := true, false
		for old.left > 0 || next.left > 0 {
			if p.rest == "" {
				return p.bad("truncated hunk")
			}
			raw := p.take()
			// Git may suppress the prefix of blank context lines.
			if raw == "" {
				raw = " "
			}
			noLF := p.peek() == `\ No newline at end of file`
			if noLF {
				p.take()
			}
			var c review.Change
			switch raw[0] {
			case '-':
				c.Old = old.start
				f.Deleted++
			case '+':
				c.New = next.start
				f.Added++
			case ' ':
			default:
				return p.bad("invalid hunk line")
			}
			if raw[0] != '+' && !old.consume(noLF) || raw[0] != '-' && !next.consume(noLF) {
				return p.bad("hunk line count mismatch")
			}
			if raw[0] == ' ' {
				// One @@ range can contain several edits with shared
				// context. Expose each as its own logical change block.
				first = true
				continue
			}
			c.Hunk, c.Header = first, header
			first, changed, header = false, true, ""
			f.appendLine(c, raw[1:], noLF)
		}
		if !changed {
			return p.bad("hunk contains no changes")
		}
	}
	if len(f.Changes) == 0 {
		return p.bad("missing hunk")
	}
	return nil
}

func boundary(text string, n int) int {
	if n >= len(text) {
		return len(text)
	}
	for !utf8.RuneStart(text[n]) {
		n--
	}
	return n
}

// Match review.WalkChanges: Git's marker occupies one byte of the first
// fragment. Only the final fragment owns a terminator or EOF notice.
func (f *File) appendLine(c review.Change, text string, noLF bool) {
	crlf := false
	if !noLF {
		text, crlf = strings.CutSuffix(text, "\r")
	}
	limit := 4095
	for len(text) > limit {
		n := boundary(text, limit)
		c.Text = text[:n]
		f.Changes = append(f.Changes, c)
		text = text[n:]
		limit = 4096
		c.Continued, c.Hunk, c.Header = true, false, ""
	}
	c.Text, c.CRLF, c.NoNewline = text, crlf, noLF
	f.Changes = append(f.Changes, c)
}
