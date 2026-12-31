package outline

import (
	"context"
	"errors"

	"github.com/lvdousha26/diffrail/internal/review"
)

const pageSize = 64

// SourcePage converts a zero-based record offset, including continuations.
func SourcePage(record int) int { return record / pageSize }

var ErrPage = errors.New("invalid source page")

type Page struct {
	Path          string `json:"path"`
	OldPath       string `json:"oldPath"`
	Status        string `json:"status"`
	Reading       bool   `json:"reading,omitempty"`
	PhysicalLines int    `json:"physicalLines,omitempty"`
	Files         int    `json:"files"`
	Pages         int    `json:"pages"`
	Total         int    `json:"total"`
	Unavailable   bool   `json:"unavailable,omitempty"`
	Lines         []Line `json:"lines"`
}

type Line struct {
	Hunk      bool   `json:"hunk,omitempty"`
	Header    string `json:"header,omitempty"`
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
	p := Page{Path: f.Path, OldPath: f.OldPath, Status: f.Status, Reading: f.Reading, Files: len(scope.Files), Lines: []Line{}}
	scope.Files = scope.Files[file : file+1]
	previous := 0
	err := walkRecords(ctx, r, mode, scope, localSource, func(_ int, line review.Change) error {
		if f.Reading && line.New != previous {
			p.PhysicalLines++
		}
		if SourcePage(p.Total) == page {
			header := ""
			if f.Reading && (line.Hunk || len(p.Lines) == 0 || line.New > previous+1) {
				header = line.Header
			}
			p.Lines = append(p.Lines, Line{
				Hunk: line.Hunk, Header: header, Old: line.Old, New: line.New, Text: line.Text,
				Continued: line.Continued, CRLF: line.CRLF, NoNewline: line.NoNewline,
			})
		}
		p.Total++
		previous = line.New
		return nil
	})
	if errors.Is(err, review.ErrNotText) && p.Files > 1 && page == 0 {
		// The representative scan may only discover a non-text sibling
		// when its page is opened. Discard the whole prefix, keep navigation.
		p.Unavailable, p.Lines, p.Total, p.Pages = true, []Line{}, 0, 1
		p.PhysicalLines = 0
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
