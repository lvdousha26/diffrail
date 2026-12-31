// Package outline maps a bounded list of model inputs back to exact portions
// of a change or document. The model assigns IDs, never paths or line numbers.
package outline

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/paper"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

const (
	maxItems    = provider.MaxItems
	maxLabel    = 420
	sampleBytes = 1280
	blockLines  = 36
	maxProbes   = 3
)

var ErrEmpty = errors.New("no eligible changes")

// A scope holds either complete files or ordered, disjoint intervals in one
// file. Intervals count streamed records, so even a single long line can be
// inspected in pieces. Their bounds are never supplied by the browser.
type Scope struct {
	Files []review.File
	spans []span
}

type span struct {
	start, end int
	lines      [4]int
	hunk       bool
}

// Ranges maps the streamed records to inclusive old/new line intervals.
// A missing side has two zeroes. Whole-file scopes have no intervals.
func (s Scope) Ranges() [][4]int {
	if len(s.spans) == 0 {
		return nil
	}
	ranges := make([][4]int, len(s.spans))
	for i, part := range s.spans {
		ranges[i] = part.lines
	}
	return ranges
}

func (s *span) record(index int, c review.Change) {
	if index == s.start {
		s.hunk = c.Hunk
	}
	s.end = index + 1
	s.include([4]int{c.Old, c.Old, c.New, c.New})
}

func (s *span) include(lines [4]int) {
	for _, i := range [...]int{0, 2} {
		if lines[i] != 0 && (s.lines[i] == 0 || lines[i] < s.lines[i]) {
			s.lines[i] = lines[i]
		}
		s.lines[i+1] = max(s.lines[i+1], lines[i+1])
	}
}

// Unchanged lines do not appear in the record stream. Even adjacent record
// indices must stay separate at a hunk boundary to avoid selecting that gap.
func appendSpan(parts []span, part span) []span {
	if n := len(parts); n > 0 {
		tail := &parts[n-1]
		if part.start < tail.end || part.start == tail.end && !part.hunk {
			tail.end = max(tail.end, part.end)
			tail.include(part.lines)
			return parts
		}
	}
	return append(parts, part)
}

type Detail struct {
	Path       string `json:"path"`
	Files      int    `json:"files"`
	Reading    bool   `json:"reading,omitempty"`
	Lines      int    `json:"lines,omitempty"`
	Old        int    `json:"old"`
	New        int    `json:"new"`
	Added      int    `json:"added"`
	Deleted    int    `json:"deleted"`
	Incomplete bool   `json:"incomplete"`
	Partial    bool   `json:"partial"`
	Expandable bool   `json:"expandable"`
}

func (d *Detail) addCounts(other Detail) {
	d.Added += other.Added
	d.Deleted += other.Deleted
	d.Lines += other.Lines
	d.Reading = d.Reading || other.Reading
}

// A document shares the new-side coordinate for navigation, but a physical
// line is counted once as source text, never as an addition.
func (d *Detail) countLine(line review.Change) (byte, int) {
	prefix, number, count := byte('+'), line.New, &d.Added
	if d.Reading {
		prefix, count = 'L', &d.Lines
	} else if line.Old > 0 {
		prefix, number, count = '-', line.Old, &d.Deleted
	}
	if !line.Continued {
		*count++
	}
	return prefix, number
}

type candidate struct {
	scope           Scope
	detail          Detail
	samplePath      string // Representative before widening a scope to several files.
	label, evidence string
	tail            string // Last intact block when the middle was omitted.
}

type Plan []candidate

func (p Plan) Items() []provider.Item {
	items := make([]provider.Item, len(p))
	for i, c := range p {
		evidence := c.evidence
		if c.tail != "" {
			evidence = excerpt(evidence, c.tail)
		}
		items[i] = provider.Item{
			ID: i + 1, Label: truncate(Redact(c.label), maxLabel), Evidence: Redact(evidence),
			Partial: c.detail.Partial,
		}
	}
	return items
}

// Combine is called after the provider has validated the exact partition.
// Preserve source order even when the model orders evidence by importance.
func (p Plan) Combine(ids []int) (Scope, Detail) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	var scope Scope
	var d Detail
	for i, id := range ids {
		c := p[id-1]
		if i == 0 {
			d.Path, d.Old, d.New = c.detail.Path, c.detail.Old, c.detail.New
		}
		if i == 0 || len(c.scope.spans) == 0 {
			scope.Files = append(scope.Files, c.scope.Files...)
		}
		scope.spans = append(scope.spans, c.scope.spans...)
		d.addCounts(c.detail)
		d.Partial = d.Partial || c.detail.Partial
		d.Incomplete = d.Incomplete || c.detail.Incomplete
		d.Expandable = d.Expandable || c.detail.Expandable
	}
	d.Files = len(scope.Files)
	d.Expandable = d.Expandable || len(ids) > 1
	return scope, d
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// Redact intact blocks before cutting a value away from its field name.
// Only the final candidates incur this cost, not every discarded line.
func excerpt(a, b string) string {
	const gap = "\n…\n"
	if a == b {
		a = Redact(a)
		if len(a) <= sampleBytes {
			return a
		}
		b = a
	} else {
		a, b = Redact(a), Redact(b)
	}
	n := (sampleBytes - len(gap)) / 2
	offset := max(0, len(b)-n)
	for offset < len(b) && !utf8.RuneStart(b[offset]) {
		offset++
	}
	return truncate(a, n) + gap + b[offset:]
}

func (c *candidate) limitSample() {
	if c.tail == "" && len(c.evidence) > sampleBytes {
		c.tail = c.evidence
		c.detail.Partial, c.detail.Expandable = true, true
	}
}

// Prepare scans only representatives for a broad file list. Once a single
// file is opened, its changes are streamed into a bounded set of candidates.
func Prepare(ctx context.Context, r *review.Repo, mode string, scope Scope) (Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A broad group can disclose names even for files that are never
	// sampled. Keep credential stores out of its path range and labels.
	if slices.ContainsFunc(scope.Files, sensitive) {
		scope.Files = slices.DeleteFunc(slices.Clone(scope.Files), sensitive)
	}
	if len(scope.Files) == 0 {
		return nil, ErrEmpty
	}
	if len(scope.Files) == 1 {
		return filePlan(ctx, r, mode, scope, modelInput)
	}
	var out Plan
	n := min(len(scope.Files), maxItems)
	for i := range n {
		first, end := i*len(scope.Files)/n, (i+1)*len(scope.Files)/n
		c, err := sampleFiles(ctx, r, mode, scope.Files[first:end])
		if err != nil {
			return nil, err
		}
		if len(c.scope.Files) > 0 {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, ErrEmpty
	}
	return out, nil
}

func sensitive(f review.File) bool {
	return SensitivePath(f.Path) || SensitivePath(f.OldPath)
}

// Prefer the most changed file. Invalid text may be detectable only at EOF.
// Avoid scanning a whole directory on repeated failures, and leave untried
// paths available for a narrower review without claiming to have read them.
func sampleFiles(ctx context.Context, r *review.Repo, mode string, files []review.File) (candidate, error) {
	var c candidate
	for attempt := 0; attempt < maxProbes; attempt++ {
		rep := 0
		for j, f := range files {
			if f.Added+f.Deleted+f.Lines > files[rep].Added+files[rep].Deleted+files[rep].Lines {
				rep = j
			}
		}
		f := files[rep]
		plan, err := filePlan(ctx, r, mode, Scope{Files: []review.File{f}}, modelInput)
		if errors.Is(err, review.ErrNotText) {
			if len(files) == 1 {
				return candidate{}, nil
			}
			if attempt == 0 {
				files = slices.Clone(files)
			}
			files = slices.Delete(files, rep, rep+1)
			continue
		}
		if err != nil {
			return candidate{}, err
		}
		c = plan[0]
		for _, part := range plan[1:] {
			c = join(c, part)
		}
		c.limitSample()
		f.Added, f.Deleted, f.Lines = c.detail.Added, c.detail.Deleted, c.detail.Lines
		c.label = fileLabel(f)
		c.samplePath = f.Path
		break
	}
	c.scope = Scope{Files: files}
	if len(files) == 1 && c.label != "" {
		return c, nil
	}
	description := "Metadata only. No code sampled."
	if files[0].Reading {
		description = "Metadata only. No text sampled."
	}
	if c.label != "" {
		description = "Sample: " + c.label
	}
	c.label = fmt.Sprintf("Files (%d) from %s to %s. %s", len(files),
		truncate(Redact(files[0].Path), 100), truncate(Redact(files[len(files)-1].Path), 100), description)
	for _, other := range files {
		if other.Path == c.detail.Path {
			continue
		}
		c.detail.Incomplete = c.detail.Incomplete || !other.HasStats()
		c.detail.addCounts(Detail{Reading: other.Reading, Lines: other.Lines, Added: other.Added, Deleted: other.Deleted})
	}
	c.detail.Path, c.detail.Files = files[0].Path, len(files)
	c.detail.Old, c.detail.New = 0, 0
	c.detail.Partial, c.detail.Expandable = true, true
	return c, nil
}

func fileLabel(f review.File) string {
	if f.Reading {
		if f.Lines == 0 {
			return "Document " + f.Path + " (empty document)"
		}
		return fmt.Sprintf("Document %s · lines 1–%d", f.Path, f.Lines)
	}
	label := f.Path
	if f.OldPath != "" {
		label = f.OldPath + " → " + f.Path
	}
	return fmt.Sprintf("%s %s (+%d -%d)", f.Status, label, f.Added, f.Deleted)
}

type recordUse uint8

const (
	localSource recordUse = iota
	modelInput
	paperInput
)

// Use the same numbering for preparing model input and local evidence.
func walkRecords(ctx context.Context, r *review.Repo, mode string, s Scope, use recordUse, visit func(int, review.Change) error) error {
	forModel := use != localSource
	f := s.Files[0]
	idx, region := 0, 0
	var previous, section string
	var hidden, privateOld, privateNew bool
	err := r.WalkChanges(ctx, mode, f, func(line review.Change) error {
		// Carry the section into a nested scope or page that starts after
		// its heading. Only Hunk marks the actual boundary.
		if use == paperInput {
			// Track headings outside the selected spans too. Keep physical
			// page markers in the record stream without splitting arguments.
			if !line.Continued {
				if title, role := paper.Heading(line.Text); title != "" {
					section = Redact(title)
					if role != "" {
						section = role + " · " + section
					}
					line.Hunk = true
				} else if line.Text == "\f" {
					line.Hunk = false
				}
			}
			line.Header = section
		} else if f.Reading {
			if line.Hunk {
				section = line.Header
				if forModel {
					section = truncate(Redact(section), maxLabel)
				}
			}
			line.Header = section
		}
		// A credential assignment may span several 4096-byte fragments.
		// Track it even before the requested span. Ordinary lines do not
		// need this additional check, and the local viewer stays verbatim.
		if forModel {
			if !line.Continued {
				hidden = false
			} else if hidden {
				line.Text = redacted
			} else {
				line.Text, hidden = redactContinuation(previous, line.Text)
			}
			previous = line.Text
			private := &privateNew
			if line.Old > 0 {
				private = &privateOld
			}
			line.Text = maskPrivate(line.Text, private)
			if *private && line.Header != "" {
				line.Header = redacted
				if f.Reading && line.Hunk {
					section = redacted
				}
			}
		}
		n := idx
		idx++
		if len(s.spans) > 0 {
			for region < len(s.spans) && n >= s.spans[region].end {
				region++
			}
			if region == len(s.spans) || n < s.spans[region].start {
				return nil
			}
		}
		return visit(n, line)
	})
	if err != nil {
		return err
	}
	if len(s.spans) > 0 && idx < s.spans[len(s.spans)-1].end {
		return review.ErrStale
	}
	return nil
}

func PreparePaper(ctx context.Context, r *review.Repo, mode string, scope Scope) (Plan, error) {
	if len(scope.Files) != 1 || !scope.Files[0].Reading || sensitive(scope.Files[0]) {
		return nil, ErrEmpty
	}
	return filePlan(ctx, r, mode, scope, paperInput)
}

func filePlan(ctx context.Context, r *review.Repo, mode string, scope Scope, use recordUse) (Plan, error) {
	f := scope.Files[0]
	var p Plan
	var block candidate
	var text strings.Builder
	var region int
	width, weight := 1, 0
	// Pair adjacent blocks when the sample fills up. Double the size of
	// subsequent buckets so the tail gets the same resolution as the head.
	flush := func() {
		if text.Len() == 0 {
			return
		}
		block.evidence = text.String()
		text.Reset()
		if weight == width {
			weight = 0
		}
		if weight == 0 && len(p) == maxItems {
			for i := range maxItems / 2 {
				p[i] = join(p[i*2], p[i*2+1])
			}
			p = p[:maxItems/2]
			width *= 2
		}
		if weight == 0 {
			p = append(p, block)
		} else {
			p[len(p)-1] = join(p[len(p)-1], block)
		}
		weight++
		block = candidate{}
	}
	err := walkRecords(ctx, r, mode, scope, use, func(index int, line review.Change) error {
		boundary := line.Hunk
		if region < len(scope.spans) && index >= scope.spans[region].end {
			region++
			boundary = true
		}
		if text.Len() != 0 && (boundary || text.Len()+len(line.Text)+18 > sampleBytes ||
			index-block.scope.spans[0].start >= blockLines) {
			flush()
		}
		if text.Len() == 0 {
			block.scope = Scope{Files: scope.Files, spans: []span{{start: index}}}
			block.detail = Detail{Path: f.Path, Files: 1, Reading: f.Reading, Old: line.Old, New: line.New}
			if line.Header != "" && (!f.Reading || line.Header != line.Text) {
				text.WriteString(line.Header)
				text.WriteByte('\n')
			}
		}
		block.scope.spans[0].record(index, line)
		prefix, number := block.detail.countLine(line)
		fmt.Fprintf(&text, "%c%d ", prefix, number)
		if line.Continued {
			text.WriteString("…")
		}
		text.WriteString(line.Text)
		text.WriteByte('\n')
		return nil
	})
	if err != nil {
		return nil, err
	}
	flush()
	if len(p) == 0 {
		if len(scope.spans) > 0 {
			return nil, review.ErrStale
		}
		return Plan{{scope: scope, label: fileLabel(f), detail: Detail{Path: f.Path, Files: 1, Reading: f.Reading, Partial: !f.Reading}}}, nil
	}
	for i := range p {
		d := &p[i].detail
		if f.Reading {
			p[i].label = fmt.Sprintf("Document %s · part %d/%d · L%d", f.Path, i+1, len(p), d.New)
		} else {
			p[i].label = fmt.Sprintf("%s %s · part %d/%d · +%d -%d", f.Status, f.Path, i+1, len(p), d.Added, d.Deleted)
		}
		if len(p) > 1 {
			p[i].limitSample()
		}
	}
	return p, nil
}

func join(a, b candidate) candidate {
	for _, sp := range b.scope.spans {
		a.scope.spans = appendSpan(a.scope.spans, sp)
	}
	a.detail.addCounts(b.detail)
	a.detail.Expandable = true
	if a.tail == "" && b.tail == "" && len(a.evidence)+len(b.evidence) <= sampleBytes {
		a.evidence += b.evidence
	} else {
		a.tail = cmp.Or(b.tail, b.evidence)
		a.detail.Partial = true
	}
	return a
}
