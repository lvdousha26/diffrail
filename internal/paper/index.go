package paper

import (
	"context"
	"sort"
	"strings"

	"github.com/lvdousha26/diffrail/internal/review"
)

const (
	maxSections    = 4096
	maxOccurrences = 8192
	maxHits        = 8
	maxRows        = 3 // Extra lines attached to a caption.
)

// Hit is an extracted caption or a passage referring to it. Coordinates are
// physical text lines, inclusive and one-based. Text is for local display.
type Hit struct {
	Line, End   int
	Label, Text string
	Caption     bool
}

type section struct {
	line        int
	title, role string
}

type occurrence struct {
	Hit
	key string
}

type mentions struct {
	caption int // one-based position in the index; -1 if ambiguous
	body    []int
}

// Index is immutable after Build. Store only headings, references and offsets
// for split lines, not a second copy of the full document.
type Index struct {
	sections    []section
	occurrences []occurrence
	byKey       map[string]*mentions
	continued   []int
	blank       []uint64
	lines       int
}

func Build(ctx context.Context, repo *review.Repo, mode string, file review.File) (*Index, error) {
	if repo == nil || repo.Kind != "document" || !file.Reading {
		return nil, review.ErrNotText
	}
	idx := &Index{}
	b := scanner{Index: idx}
	err := repo.WalkChanges(ctx, mode, file, func(c review.Change) error {
		if c.Continued {
			idx.continued = append(idx.continued, c.New)
			return nil
		}
		idx.lines = c.New
		text := strings.TrimSpace(c.Text)
		if text == "" {
			for len(idx.blank) <= c.New/64 {
				idx.blank = append(idx.blank, 0)
			}
			idx.blank[c.New/64] |= 1 << (c.New % 64)
		}
		b.scan(c.New, text)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A LaTeX caption can precede its label by several lines.
	sort.SliceStable(idx.occurrences, func(i, j int) bool {
		return idx.occurrences[i].Line < idx.occurrences[j].Line
	})
	idx.byKey = make(map[string]*mentions)
	for i, o := range idx.occurrences {
		m := idx.byKey[o.key]
		if m == nil {
			m = &mentions{}
			idx.byKey[o.key] = m
		}
		if o.Caption {
			if m.caption != 0 {
				m.caption = -1
			} else {
				m.caption = i + 1
			}
		} else if len(m.body) < 3 {
			m.body = append(m.body, i)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return idx, nil
}

// Record returns the zero-based index of the first fragment of a text line.
func (idx *Index) Record(line int) int {
	if line <= 0 || line > idx.lines {
		return 0
	}
	return line - 1 + sort.SearchInts(idx.continued, line)
}

// Keep page separators in coverage counts, but exclude them from the
// highlighted citation and its destination page.
func (idx *Index) Trim(start, end int) (int, int) {
	blank := func(line int) bool {
		return line > 0 && line/64 < len(idx.blank) && idx.blank[line/64]&(1<<(line%64)) != 0
	}
	for start < end && blank(start) {
		start++
	}
	for end > start && blank(end) {
		end--
	}
	return start, end
}

func (idx *Index) at(line int) section {
	i := sort.Search(len(idx.sections), func(i int) bool { return idx.sections[i].line > line })
	if i == 0 || line > idx.lines {
		return section{}
	}
	return idx.sections[i-1]
}

func (idx *Index) Section(line int) string { return idx.at(line).title }
func (idx *Index) Role(line int) string    { return idx.at(line).role }

// Find resolves references in the supplied range to captions first, followed
// by a few reverse links. Never choose between duplicate caption numbers.
// Bound the work even for a repeated citation in a very large source range.
func (idx *Index) Find(start, end int) []Hit {
	if start < 1 || end < start {
		return nil
	}
	rows := idx.occurrences
	first := sort.Search(len(rows), func(i int) bool { return rows[i].Line >= start-maxRows })
	var hits, refs []Hit
	seen := make(map[string]bool)
	for _, o := range rows[first:min(first+64, len(rows))] {
		if o.Line > end || len(hits) == maxHits {
			break
		}
		if o.End < start || seen[o.key] {
			continue
		}
		m := idx.byKey[o.key]
		if m.caption <= 0 {
			if o.Caption {
				hits = append(hits, o.Hit)
			}
			continue
		}
		seen[o.key] = true
		c := rows[m.caption-1].Hit
		hits = append(hits, c)
		for _, i := range m.body {
			if len(refs) == maxHits {
				break
			}
			ref := rows[i].Hit
			ref.Label = c.Label
			refs = append(refs, ref)
		}
	}
	return append(hits, refs[:min(maxHits-len(hits), len(refs))]...)
}
