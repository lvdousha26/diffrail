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

	"github.com/lvdousha26/diffrail/internal/affinity"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Leave room for two 4096-byte fragments with their diff markers.
const fullBlockBytes = (8 << 10) + 4
const hunkGap = "\n@@"

// Block retains the exact local range independently of the redacted model
// input. The batch owner assigns Item.ID when assembling a request.
type Block struct {
	Scope  Scope
	Detail Detail
	Item   provider.Item
	Key    string
	// Original, bounded hunks completed while emitting this block. Only
	// populated when the risk scanner and the model use different cuts.
	riskHunks []Block
}

// WalkBlocks visits every eligible code block or document section in source order.
// It splits only at record boundaries, even for a long UTF-8 line. Callers
// must discard the entire file on error, including an invalid final record.
func WalkBlocks(ctx context.Context, r *review.Repo, mode string, f review.File, visit func(Block) error) error {
	return walkBlocks(ctx, r, mode, f, modelInput, visit)
}

func WalkPaperBlocks(ctx context.Context, r *review.Repo, mode string, f review.File, visit func(Block) error) error {
	return walkBlocks(ctx, r, mode, f, paperInput, visit)
}

func walkBlocks(ctx context.Context, r *review.Repo, mode string, f review.File, use recordUse, visit func(Block) error) error {
	if visit == nil {
		return errors.New("missing block visitor")
	}
	if sensitive(f) {
		return review.ErrNotText
	}

	scope := Scope{Files: []review.File{f}}
	kind := f.Status
	if f.Reading {
		kind = "Document"
	}
	metadata := kind + " " + truncate(Redact(f.Path), maxLabel)
	if !f.Reading && f.OldPath != "" {
		metadata += " from " + truncate(Redact(f.OldPath), maxLabel)
	}
	if old, next := f.Modes(); !f.Reading && old != "" && old != next {
		metadata += " mode " + old + " → " + next
	}

	var b, risk fullBlock
	var cuts codeCuts
	if !f.Reading {
		cuts.ext = affinity.CodeExt(f.Path)
	}
	checkHunks := cuts.ext != "" && riskPath(f.Path)
	hunks := []Block{}
	finishHunk := func() {
		if len(risk.scope.spans) > 0 {
			risk.detail.Path = f.Path
			hunks = append(hunks, Block{Scope: risk.scope, Detail: risk.detail, Item: provider.Item{
				Evidence: strings.ReplaceAll(risk.code.String(), "\x00", ""),
			}})
			risk = fullBlock{}
		}
	}
	flush := func(header string, more bool) error {
		block := b.finish(f, metadata, header, more)
		if checkHunks {
			// An empty, non-nil slice defers the check until the rest of
			// this hunk arrives, including replacements on its other side.
			block.riskHunks = hunks
			hunks = []Block{}
		}
		b = fullBlock{}
		return visit(block)
	}

	err := walkRecords(ctx, r, mode, scope, use, func(index int, line review.Change) error {
		line.Text = Redact(line.Text)
		if line.Hunk {
			line.Header = truncate(Redact(line.Header), maxLabel)
		}
		if checkHunks {
			if line.Hunk || risk.full(len(line.Text)) {
				finishHunk()
			}
			risk.add(scope.Files, index, line)
		}
		// A document can start with a blank line. Its scope is already
		// nonempty even though the evidence buffer still has length zero.
		header := cuts.header
		if cuts.advance(&b, line) && len(b.scope.spans) > 0 {
			if err := flush(header, line.Continued); err != nil {
				return err
			}
		}
		b.add(scope.Files, index, line)
		return nil
	})
	if err != nil {
		return err
	}
	if len(b.scope.spans) == 0 {
		// An empty file, rename or mode-only change has a source location
		// even though Git emitted no change records.
		b.scope = scope
		if f.Reading {
			metadata += " (empty document)"
		} else {
			metadata += " (no line changes)"
		}
	}
	finishHunk()
	if err := flush(cuts.header, false); err != nil {
		return err
	}
	return ctx.Err()
}

type fullBlock struct {
	scope     Scope
	detail    Detail
	code      strings.Builder
	continued bool
	crlf      int
	noLF      string
}

func (b *fullBlock) full(extra int) bool {
	// Allow for the newline, the diff marker and the CRLF placeholder.
	return b.code.Len()+extra+3 > fullBlockBytes
}

func (b *fullBlock) add(files []review.File, index int, line review.Change) {
	first := len(b.scope.spans) == 0
	if first {
		b.scope.Files = files
		b.detail.Reading = files[0].Reading
		b.continued = line.Continued
	} else if line.Hunk {
		// Keep a gap visible in the prompt and in the content fingerprint.
		b.code.WriteString(hunkGap)
	}
	if first || line.Hunk {
		b.scope.spans = append(b.scope.spans, span{start: index})
	}
	b.scope.spans[len(b.scope.spans)-1].record(index, line)
	sign, _ := b.detail.countLine(line)
	b.detail.Old = cmp.Or(b.detail.Old, line.Old)
	b.detail.New = cmp.Or(b.detail.New, line.New)
	if !line.Continued && !first {
		b.code.WriteByte('\n')
	}
	if !b.detail.Reading && (!line.Continued || first) {
		b.code.WriteByte(sign)
	}
	b.code.WriteString(line.Text)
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
	d.Files, d.Path, d.Reading = 1, f.Path, f.Reading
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
		lines := d.Added + d.Deleted + d.Lines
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
		metadata += " no final newline"
		if !f.Reading {
			metadata += " on " + b.noLF
		}
	}

	// Location is deliberately excluded. A new hunk above an unchanged
	// block should not charge for the same text again.
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\x00%s\x00%s\x00%s", f.Path, f.OldPath, metadata, code)
	label := metadata
	if d.Old != 0 {
		label += fmt.Sprintf(" -%d", d.Old)
	}
	if f.Reading && d.New != 0 {
		label += fmt.Sprintf(" L%d", d.New)
	} else if d.New != 0 {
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
