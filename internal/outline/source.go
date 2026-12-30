package outline

import (
	"context"
	"errors"

	"github.com/lvdousha26/diffrail/internal/review"
)

const pageSize = 64

var ErrPage = errors.New("invalid source page")

type Page struct {
	Path        string `json:"path"`
	OldPath     string `json:"oldPath"`
	Status      string `json:"status"`
	Files       int    `json:"files"`
	Pages       int    `json:"pages"`
	Total       int    `json:"total"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Lines       []Line `json:"lines"`
}

type Line struct {
	Hunk      bool   `json:"hunk,omitempty"`
	Old       int    `json:"old"`
	New       int    `json:"new"`
	Text      string `json:"text"`
	Continued bool   `json:"continued"`
	CRLF      bool   `json:"crlf,omitempty"`
	NoNewline bool   `json:"noNewline,omitempty"`
}

// Source returns original, unredacted records only to the local viewer.
// Keep a single page in memory, including when the ordinary patch is too big.
func Source(ctx context.Context, r *review.Repo, mode string, scope Scope, file, page int) (Page, error) {
	if file < 0 || file >= len(scope.Files) || page < 0 {
		return Page{}, ErrPage
	}
	f := scope.Files[file]
	p := Page{Path: f.Path, OldPath: f.OldPath, Status: f.Status, Files: len(scope.Files), Lines: []Line{}}
	scope.Files = scope.Files[file : file+1]
	err := walkRecords(ctx, r, mode, scope, false, func(_ int, line review.Change) error {
		if p.Total/pageSize == page {
			p.Lines = append(p.Lines, Line{
				Hunk: line.Hunk, Old: line.Old, New: line.New, Text: line.Text,
				Continued: line.Continued, CRLF: line.CRLF, NoNewline: line.NoNewline,
			})
		}
		p.Total++
		return nil
	})
	if errors.Is(err, review.ErrNotText) && p.Files > 1 && page == 0 {
		// The representative scan may only discover a non-text sibling
		// when its page is opened. Discard the whole prefix, keep navigation.
		p.Unavailable, p.Lines, p.Total, p.Pages = true, []Line{}, 0, 1
		return p, nil
	}
	if err != nil {
		return Page{}, err
	}
	p.Pages = max(1, (p.Total+pageSize-1)/pageSize)
	if page >= p.Pages {
		return Page{}, ErrPage
	}
	return p, nil
}
