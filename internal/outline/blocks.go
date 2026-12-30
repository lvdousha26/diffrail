package outline

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Leave room for two 4096-byte fragments with their diff markers.
const fullBlockBytes = (8 << 10) + 4

// Block retains the exact local range independently of the redacted model
// input. The batch owner assigns Item.ID when assembling a request.
type Block struct {
	Scope  Scope
	Detail Detail
	Item   provider.Item
	Key    string
}

// WalkBlocks visits every eligible hunk in source order. Split only at Git
// record boundaries, even for a UTF-8 line spanning many records. Callers
// must discard the entire file on error, including an invalid final record.
func WalkBlocks(ctx context.Context, r *review.Repo, mode string, f review.File, visit func(Block) error) error {
	if visit == nil {
		return errors.New("missing block visitor")
	}
	if SensitivePath(f.Path) || SensitivePath(f.OldPath) {
		return review.ErrNotText
	}

	scope := Scope{Files: []review.File{f}}
	metadata := f.Status + " " + truncate(Redact(f.Path), maxLabel)
	if f.OldPath != "" {
		metadata += " from " + truncate(Redact(f.OldPath), maxLabel)
	}
	if old, next := f.Modes(); old != "" && old != next {
		metadata += " mode " + old + " → " + next
	}

	var b fullBlock
	var header string
	var privateOld, privateNew bool
	flush := func(more bool) error {
		block := b.finish(f, metadata, header, more)
		b = fullBlock{}
		return visit(block)
	}

	err := walkRecords(ctx, r, mode, scope, true, func(index int, line review.Change) error {
		private := &privateNew
		if line.Old > 0 {
			private = &privateOld
		}
		text := maskRecord(line.Text, private)
		if b.code.Len() > 0 && (line.Hunk || b.code.Len()+len(text)+3 > fullBlockBytes) {
			if err := flush(line.Continued); err != nil {
				return err
			}
		}
		if line.Hunk {
			header = Redact(line.Header)
		}
		if b.code.Len() == 0 {
			b.scope = Scope{Files: scope.Files, spans: []span{{start: index}}}
			b.continued = line.Continued
		}
		b.scope.spans[0].record(index, line)
		b.write(line, text)
		return nil
	})
	if err != nil {
		return err
	}
	if b.code.Len() == 0 {
		// An empty file, rename or mode-only change has a source location
		// even though Git emitted no change records.
		b.scope = scope
		metadata += " (no line changes)"
	}
	if err := flush(false); err != nil {
		return err
	}
	return ctx.Err()
}

// Keep a placeholder per affected record even when a private key crosses
// blocks. Separate sides prevent a removed key from hiding unrelated additions.
func maskRecord(text string, private *bool) string {
	if strings.Contains(text, "PRIVATE KEY") {
		start, end := privateBlock.MatchString(text), orphanEnd.MatchString(text)
		if start || end {
			*private = start && !end
			return Redact(text)
		}
	}
	if *private {
		return redacted
	}
	return Redact(text)
}

type fullBlock struct {
	scope     Scope
	detail    Detail
	code      strings.Builder
	continued bool
	crlf      int
	noLF      string
}

func (b *fullBlock) write(line review.Change, text string) {
	sign := byte('+')
	number, count := &b.detail.New, &b.detail.Added
	if line.Old > 0 {
		sign = '-'
		number, count = &b.detail.Old, &b.detail.Deleted
	}
	if *number == 0 {
		*number = max(line.New, line.Old)
	}
	if !line.Continued {
		*count++
		if b.code.Len() != 0 {
			b.code.WriteByte('\n')
		}
	}
	if !line.Continued || b.code.Len() == 0 {
		b.code.WriteByte(sign)
	}
	b.code.WriteString(text)
	if line.CRLF {
		// WalkChanges rejects NUL input. Use this placeholder so removing
		// repeated CRLF markers cannot erase a literal CR in source code.
		b.code.WriteByte(0)
		b.crlf++
	}
	if line.NoNewline {
		b.noLF += string(sign)
	}
}

func (b *fullBlock) finish(f review.File, metadata, header string, more bool) Block {
	d := b.detail
	d.Files, d.Path = 1, f.Path
	code := b.code.String()
	if header != "" {
		metadata += " @ " + header
	}
	if b.continued {
		metadata += " (line continuation)"
	}
	if more {
		metadata += " (line continues)"
	}
	if b.crlf > 0 {
		lines := d.Added + d.Deleted
		if b.continued {
			lines++
		}
		if more {
			lines--
		}
		if b.crlf == lines-len(b.noLF) {
			code = strings.ReplaceAll(code, "\x00", "")
			metadata += " CRLF"
		} else {
			code = strings.ReplaceAll(code, "\x00", "\r")
			metadata += " mixed LF/CRLF"
		}
	}
	if b.noLF != "" {
		metadata += " no final newline on " + b.noLF
	}

	// Location is deliberately excluded. A new hunk above an unchanged
	// block should not charge for the same text again.
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\x00%s\x00%s\x00%s", f.Path, f.OldPath, metadata, code)
	label := metadata
	if d.Old != 0 {
		label += fmt.Sprintf(" -%d", d.Old)
	}
	if d.New != 0 {
		label += fmt.Sprintf(" +%d", d.New)
	}
	return Block{Scope: b.scope, Detail: d, Item: provider.Item{Label: label, Evidence: code}, Key: hex.EncodeToString(hash.Sum(nil))}
}

// MergeScopes returns one source scope per file. The same change may arrive
// from several subtopics, in any order. Preserve gaps between disjoint spans.
func MergeScopes(scopes []Scope) []Scope {
	byPath := make(map[string]*Scope)
	for _, s := range scopes {
		for _, f := range s.Files {
			dst := byPath[f.Path]
			if dst == nil {
				dst = &Scope{Files: []review.File{f}}
				byPath[f.Path] = dst
			} else if len(dst.spans) == 0 {
				continue
			}
			if len(s.spans) == 0 {
				dst.spans = nil
			} else {
				dst.spans = append(dst.spans, s.spans...)
			}
		}
	}
	out := make([]Scope, 0, len(byPath))
	for _, s := range byPath {
		slices.SortFunc(s.spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
		merged := s.spans[:0]
		for _, part := range s.spans {
			merged = appendSpan(merged, part)
		}
		s.spans = merged
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b Scope) int { return cmp.Compare(a.Files[0].Path, b.Files[0].Path) })
	return out
}
