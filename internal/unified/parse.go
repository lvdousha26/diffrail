// Package unified reads a single unified diff into memory. Paths are display
// labels only. No part of a patch is applied, opened or passed to Git.
package unified

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/review"
)

const (
	MaxBytes = 32 << 20
	MaxFiles = 10_000
	MaxLines = 500_000
)

// File has the same representation as a static review source.
type File review.StaticFile

var (
	ErrTooLarge        = errors.New("patch exceeds 32 MiB, 10000 files or 500000 lines")
	ErrMultipleCommits = errors.New("expected one unified diff, found multiple commits")
	ErrInvalid         = errors.New("invalid unified diff")
	mailStart          = regexp.MustCompile(`(?m)^From [a-fA-F0-9]{40}(?:[a-fA-F0-9]{24})? Mon Sep 17 00:00:00 2001\r?$`)
)

// Parse requires complete, non-overlapping hunks. It returns no partial
// results on failure. File patches and changed lines share one backing string.
func Parse(patch []byte) ([]File, error) {
	if len(patch) > MaxBytes {
		return nil, ErrTooLarge
	}
	lines := bytes.Count(patch, []byte{'\n'})
	if len(patch) > 0 && patch[len(patch)-1] != '\n' {
		lines++
	}
	if lines > MaxLines {
		return nil, ErrTooLarge
	}
	if !utf8.Valid(patch) || bytes.IndexByte(patch, 0) >= 0 {
		return nil, fmt.Errorf("%w: expected UTF-8 text", ErrInvalid)
	}
	p := parser{rest: strings.TrimPrefix(string(patch), "\ufeff")}
	p.blanks()
	p.crlf = strings.HasSuffix(p.peek(), "\r")
	mail := strings.HasPrefix(p.rest, "From ")
	if mail {
		starts := mailStart.FindAllStringIndex(p.rest, 2)
		if len(starts) > 1 {
			return nil, ErrMultipleCommits
		}
		if len(starts) == 0 || starts[0][0] != 0 {
			return nil, p.bad("invalid mail header")
		}
		for p.rest != "" && !strings.HasPrefix(p.rest, "diff --git ") {
			p.take()
		}
	}
	var out []File
	seen := make(map[string]bool)
	for p.rest != "" {
		if mail && p.peek() == "-- " {
			p.take()
			if p.rest != "" {
				p.take()
			}
			p.blanks()
			if p.rest != "" {
				return nil, p.bad("unexpected mail trailer")
			}
			break
		}
		if len(out) >= MaxFiles {
			return nil, ErrTooLarge
		}
		start := p.rest
		f, err := p.file()
		if err != nil {
			return nil, err
		}
		if seen[f.Path] {
			return nil, p.bad("duplicate destination path")
		}
		seen[f.Path] = true
		f.Patch = start[:len(start)-len(p.rest)]
		out = append(out, f)
		p.blanks()
	}
	if len(out) == 0 {
		return nil, p.bad("missing file headers")
	}
	return out, nil
}

type parser struct {
	rest string
	line int
	crlf bool
}

func (p *parser) bad(reason string) error {
	return fmt.Errorf("%w near line %d: %s", ErrInvalid, max(1, p.line), reason)
}

func (p *parser) peek() string {
	line, _, _ := strings.Cut(p.rest, "\n")
	if p.crlf {
		line = strings.TrimSuffix(line, "\r")
	}
	return line
}

func (p *parser) take() string {
	line, rest, _ := strings.Cut(p.rest, "\n")
	p.rest = rest
	p.line++
	if p.crlf {
		line = strings.TrimSuffix(line, "\r")
	}
	return line
}

func (p *parser) blanks() {
	for strings.HasPrefix(p.rest, "\n") || strings.HasPrefix(p.rest, "\r\n") {
		p.take()
	}
}

func (p *parser) file() (File, error) {
	var f File
	git := strings.HasPrefix(p.rest, "diff --git ")
	if git {
		if err := p.gitHeader(&f); err != nil {
			return File{}, err
		}
		if f.Binary || !strings.HasPrefix(p.rest, "--- ") {
			return f, nil
		}
	}
	if !strings.HasPrefix(p.rest, "--- ") {
		return File{}, p.bad("expected --- and +++ file headers")
	}
	left := p.take()[4:]
	if !strings.HasPrefix(p.rest, "+++ ") {
		return File{}, p.bad("missing +++ header")
	}
	right := p.take()[4:]
	if err := fileNames(&f, left, right); err != nil {
		return File{}, p.bad(err.Error())
	}
	if err := p.hunks(&f); err != nil {
		return File{}, err
	}
	return f, nil
}
