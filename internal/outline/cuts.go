package outline

import (
	"cmp"
	"regexp"
	"strings"

	"github.com/lvdousha26/diffrail/internal/affinity"
	"github.com/lvdousha26/diffrail/internal/review"
)

var decision = regexp.MustCompile(`^(?:if|else|elif|switch|case|for|while|catch|except|match|guard)\b`)
var importLine = regexp.MustCompile(`^(?:import\s|from\s+\S+\s+import\s|#include\s)`)
var goImport = regexp.MustCompile(`^(?:"[\w./-]+"|[\w.]+\s+"[\w.-]+/[\w./-]+")$`)

// Keep this a stream: one bounded model block and one original hunk for
// risk matching. No parser, file reread or access to unredacted text.
type codeCuts struct {
	ext, header, function string
	branches              int
	blank, imports        bool
}

// advance updates the context for the next line and reports if it needs
// its own block. A definition in changed code supersedes the @@ context.
func (c *codeCuts) advance(b *fullBlock, line review.Change) bool {
	full := b.full(len(line.Text))
	if c.ext == "" || line.Continued {
		if line.Hunk {
			c.header = line.Header
		}
		return full || line.Hunk
	}
	text := strings.TrimSpace(line.Text)
	branch := decision.MatchString(text)
	var name string
	if !branch && !strings.HasPrefix(text, "//") && !strings.HasPrefix(text, "#") {
		name = affinity.Definition(c.ext, text)
	}
	imp := importLine.MatchString(text) || c.ext == ".go" && goImport.MatchString(text)
	n := b.detail.Added + b.detail.Deleted
	if len(b.scope.spans) > 0 && !full {
		last := b.scope.spans[len(b.scope.spans)-1].lines
		switch {
		case line.Hunk:
			full = n > 12 || b.continued || b.full(len(line.Text)+len(hunkGap)) ||
				name != "" || !c.nearby(last, line, imp)
		case line.New != 0 && last[1] != 0 && last[3] == 0:
			// Keep the first added line beside the removed lines.
		default:
			// Favor declarations, then dense groups of decisions. Sparse
			// code gets more room and prefers a paragraph break.
			full = n >= 80 || n >= 48 && c.blank && text != "" ||
				n >= 20 && c.branches >= 4 && branch || n >= 8 && name != ""
		}
	}
	if len(b.scope.spans) == 0 || full {
		c.branches, c.imports = 0, imp
		if line.Hunk {
			c.header = line.Header
			c.function = affinity.Definition(c.ext, line.Header)
		} else if c.header == "" {
			c.header = c.function
		}
	} else {
		c.imports = c.imports && imp
	}
	if name != "" {
		c.function = name
		// The signature is already present in the evidence. Git's
		// preceding declaration may belong to another function.
		c.header = ""
	}
	c.blank = text == ""
	if branch {
		c.branches++
	}
	return full
}

func (c *codeCuts) nearby(last [4]int, line review.Change, imp bool) bool {
	// A neighboring insertion may follow a deletion. If that side has
	// no coordinate, a large net shift should err on the side of a cut.
	gap := line.Old - cmp.Or(last[1], last[3])
	if line.New != 0 {
		gap = line.New - cmp.Or(last[3], last[1])
	}
	if gap < -16 || gap > 16 {
		return false
	}
	if c.imports && imp && (line.Header == "" || line.Header == c.header || strings.HasPrefix(line.Header, "import (")) {
		return true
	}
	// Context shared by adjacent edits in an imported @@ range may only
	// appear on its first edit. Never cross a different explicit header.
	return c.function != "" && (line.Header == "" || line.Header == c.header)
}
