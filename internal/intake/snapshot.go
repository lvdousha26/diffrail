package intake

import (
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/lvdousha26/diffrail/internal/compare"
	"github.com/lvdousha26/diffrail/internal/document"
	"github.com/lvdousha26/diffrail/internal/pull"
	"github.com/lvdousha26/diffrail/internal/review"
	"github.com/lvdousha26/diffrail/internal/unified"
)

// Pull accepts a public GitHub PR link only. It never consults the local Git
// remote, user configuration or provider credentials.
func Pull(ctx context.Context, link string) (*review.Repo, error) {
	files, title, err := pull.Fetch(ctx, link)
	if err != nil {
		return nil, err
	}
	return snapshot(title, "pr", files, 0)
}

func snapshot(name, kind string, files []unified.File, skipped int) (*review.Repo, error) {
	items := make([]review.StaticFile, len(files))
	for i := range files {
		items[i] = review.StaticFile(files[i])
	}
	return review.NewStatic(name, kind, items, skipped)
}

type pair struct {
	before, after *Entry
}

// Open compares two selections in the given order. With only one selection,
// render original content unless it is itself an explicit patch.
func Open(ctx context.Context, inputs ...Input) (*review.Repo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(inputs) < 1 || len(inputs) > 2 || inputs[0].Folder != inputs[len(inputs)-1].Folder {
		return nil, ErrInput
	}
	for _, in := range inputs {
		if err := in.check(); err != nil {
			return nil, err
		}
	}
	target := inputs[len(inputs)-1]
	name, kind := target.Name, "document"
	switch {
	case len(inputs) == 2:
		name, kind = inputs[0].Name+" → "+name, "compare"
	case target.Folder:
		kind = "project"
	default:
		if ext := strings.ToLower(path.Ext(name)); ext == ".patch" || ext == ".diff" {
			files, err := unified.Parse(target.Files[0].Data)
			if err != nil {
				return nil, err
			}
			return snapshot(name, "patch", files, 0)
		}
	}

	skipped := 0
	pairs := make(map[string]pair)
	for i, in := range inputs {
		skipped += in.Skipped
		for j := range in.Files {
			e := &in.Files[j]
			key := target.Name
			if in.Folder {
				if len(inputs) == 2 && inputs[1-i].hides(e.Path) {
					continue
				}
				if SkipPath(e.Path) {
					skipped++
					continue
				}
				key = e.Path
			}
			p := pairs[key]
			if i == len(inputs)-1 {
				p.after = e
			} else {
				p.before = e
			}
			pairs[key] = p
		}
	}
	if len(pairs) > unified.MaxFiles {
		return nil, unified.ErrTooLarge
	}
	var files []unified.File
	var size, count int
	// Bound both expanded input and output. Many small zipped documents or
	// unchanged files must not evade the extraction budget.
	budget := 2 * unified.MaxBytes
	for _, key := range slices.Sorted(maps.Keys(pairs)) {
		p := pairs[key]
		f, err := p.render(ctx, key, kind, &budget)
		if err != nil {
			if target.Folder && unreadable(err) {
				// Skip the entire pair. An unreadable version is not a deletion.
				skipped++
				continue
			}
			return nil, err
		}
		if f.Status == "" {
			continue
		}
		size += len(f.Patch)
		count += f.Added + f.Deleted
		if size > unified.MaxBytes || count > unified.MaxLines {
			return nil, unified.ErrTooLarge
		}
		files = append(files, f)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return snapshot(name, kind, files, skipped)
}

func unreadable(err error) bool {
	return errors.Is(err, document.ErrNotText) || errors.Is(err, document.ErrInvalidDOCX) ||
		errors.Is(err, document.ErrInvalidPDF) || errors.Is(err, document.ErrPDFUnavailable) || errors.Is(err, document.ErrNoText)
}

func extract(ctx context.Context, e *Entry, budget *int) (*string, error) {
	if e == nil {
		return nil, nil
	}
	text, err := document.Extract(ctx, e.Path, e.Data)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(path.Ext(e.Path), ".pdf") {
		// Keep a physical page break on its own line for both view modes.
		text = strings.ReplaceAll(text, "\f", "\f\n")
	}
	*budget -= len(text)
	if *budget < 0 {
		return nil, unified.ErrTooLarge
	}
	return &text, nil
}

func (p pair) render(ctx context.Context, name, kind string, budget *int) (unified.File, error) {
	before, err := extract(ctx, p.before, budget)
	if err != nil {
		return unified.File{}, err
	}
	after, err := extract(ctx, p.after, budget)
	if err != nil {
		return unified.File{}, err
	}
	f, err := compare.Text(ctx, name, before, after)
	if err != nil || f.Status == "" {
		return f, err
	}
	if p.before != nil && p.before.Path != name {
		f.OldPath = p.before.Path
	}
	if kind != "compare" {
		f.Paper = sections(f.Changes, path.Ext(name), kind == "document")
	}
	if kind == "document" && strings.EqualFold(path.Ext(name), ".pdf") {
		f.PDF = p.after.Data
	}
	return f, nil
}
