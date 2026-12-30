package review

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ErrNotText = errors.New("not a regular UTF-8 text file")

// Change is an addition (New) or a deletion (Old), numbered from one.
// Continued fragments belong to the preceding line. Hunk marks the first
// change after a Git hunk header, with its function context in Header.
// CRLF and NoNewline apply only to the last fragment of a line.
type Change struct {
	Old, New  int
	Text      string
	Header    string
	Hunk      bool
	Continued bool
	CRLF      bool
	NoNewline bool
}

// WalkChanges streams changes for a file returned by Scan. Each Text is at
// most 4096 bytes, without a diff marker or line ending. Discard any partial
// results on error, including a late encoding failure or concurrent edit.
func (r *Repo) WalkChanges(ctx context.Context, mode string, file File, visit func(Change) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.validatePatch(mode, file); err != nil {
		return err
	}
	if visit == nil {
		return errors.New("missing change visitor")
	}
	if file.scanMode != mode || r.static == nil && mode != "staged" && !r.Current(file) {
		return ErrStale
	}
	if !file.CanSummarize() {
		return ErrNotText
	}
	if r.static != nil {
		for _, line := range r.static.data[file.staticIndex-1].changes {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := visit(line); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	emit := func(c Change) error {
		if !utf8.ValidString(c.Text) || strings.IndexByte(c.Text, 0) >= 0 {
			return ErrNotText
		}
		return visit(c)
	}
	var err error
	if file.Status == "?" {
		err = r.walkNewFile(ctx, file, emit)
	} else {
		err = r.walkPatch(ctx, mode, file, emit)
	}
	if err != nil {
		return err
	}
	if mode != "staged" && !r.Current(file) {
		return ErrStale
	}
	return ctx.Err()
}

func (r *Repo) walkNewFile(ctx context.Context, file File, visit func(Change) error) error {
	root, err := os.OpenRoot(r.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if file.worktree == nil || checkParents(root, file.Path) != nil {
		return ErrStale
	}
	f, err := openWorkFile(root, file.Path, file.worktree)
	if err != nil {
		return err
	}
	defer f.Close()
	line := 0
	return walkLines(ctx, io.LimitReader(f, file.worktree.Size()), false, func(text []byte, c Change) error {
		if !c.Continued {
			line++
		}
		c.New, c.Text = line, string(text)
		return visit(c)
	})
}

func (r *Repo) walkPatch(ctx context.Context, mode string, file File, visit func(Change) error) error {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := r.gitCommand(ctx, patchArgs(mode, file, 0)...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// A child of Git may hold the pipe open even after Git is canceled.
	stop := context.AfterFunc(ctx, func() { pipe.Close() })
	err = readPatch(ctx, bufio.NewReaderSize(pipe, 64<<10), file, visit)
	stop()
	if err != nil {
		cancel()
		pipe.Close()
	}
	waitErr := cmd.Wait()
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if waitErr != nil {
		return fmt.Errorf("git diff: %w", waitErr)
	}
	return nil
}

// The NUL-delimited raw records precede the patch. Validate the name and
// object IDs before delivering any code, including for crossing renames.
func readPatch(ctx context.Context, in *bufio.Reader, file File, visit func(Change) error) error {
	var raw strings.Builder
	for {
		field, err := in.ReadSlice(0)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == bufio.ErrBufferFull || raw.Len()+len(field) > maxList {
			return ErrTooLarge
		}
		if err != nil {
			return ErrStale
		}
		if len(field) == 1 {
			break
		}
		raw.Write(field)
	}
	selected, total, err := patchSection(strings.TrimSuffix(raw.String(), "\x00"), file)
	if err != nil {
		return err
	}
	var section, old, next, added, deleted int
	var header string
	var hunk bool
	var priorOld, priorNew int
	err = walkLines(ctx, in, true, func(text []byte, change Change) error {
		if change.Continued {
			if priorOld == 0 && priorNew == 0 {
				return nil
			}
			change.Old, change.New, change.Text = priorOld, priorNew, string(text)
			return visit(change)
		}
		priorOld, priorNew = 0, 0
		switch {
		case bytes.HasPrefix(text, []byte("diff --git ")):
			section++
			return nil
		case section != selected || len(text) == 0:
			return nil
		case bytes.HasPrefix(text, []byte("@@ ")):
			m := hunkHeader.FindSubmatch(text)
			if m == nil {
				return ErrStale
			}
			var oldErr, newErr error
			old, oldErr = strconv.Atoi(string(m[1]))
			next, newErr = strconv.Atoi(string(m[2]))
			if oldErr != nil || newErr != nil {
				return ErrStale
			}
			// Git may truncate function context in the middle of a rune.
			suffix := bytes.TrimSpace(text[len(m[0]):])
			header = strings.ToValidUTF8(string(suffix[:min(256, len(suffix))]), "")
			hunk = true
			return nil
		case old == 0 && next == 0:
			// Skip metadata, including the --- and +++ file names.
			return nil
		}
		switch text[0] {
		case '+':
			change.New = next
			next++
			added++
		case '-':
			change.Old = old
			old++
			deleted++
		case ' ':
			old++
			next++
			return nil
		default:
			return nil
		}
		priorOld, priorNew = change.Old, change.New
		change.Text, change.Header, header = string(text[1:]), header, ""
		change.Hunk, hunk = hunk, false
		return visit(change)
	})
	if err != nil {
		return err
	}
	if section != total || file.Status != "U" && (added != file.Added || deleted != file.Deleted) {
		return ErrStale
	}
	return nil
}

var hunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,[0-9]+)? \+([0-9]+)(?:,[0-9]+)? @@`)

const (
	fragmentSize    = 4096
	noNewlineMarker = "\\ No newline at end of file\n"
)

func walkLines(ctx context.Context, in io.Reader, patch bool, visit func([]byte, Change) error) error {
	scanner := bufio.NewScanner(in)
	var noNewline bool
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		n := fragmentLength(data, atEOF)
		if n == 0 {
			return 0, nil, nil
		}
		token := data[:n]
		noNewline = atEOF && n == len(data) && token[n-1] != '\n'
		// Git adds a synthetic LF and a separate marker after a line with
		// no terminator. Consume the marker with that line, even if it
		// straddles a buffer boundary. Untracked file contents are literal.
		if patch && token[n-1] == '\n' {
			tail := data[n:]
			if !atEOF && len(tail) < len(noNewlineMarker) && bytes.HasPrefix([]byte(noNewlineMarker), tail) {
				return 0, nil, nil
			}
			if bytes.HasPrefix(tail, []byte(noNewlineMarker)) {
				// A CR before Git's synthetic LF is literal data. When the
				// preceding fragment is full, keep the CR for the next one.
				if n == fragmentSize+2 {
					return fragmentSize, token[:fragmentSize], nil
				}
				n += len(noNewlineMarker)
				noNewline = true
			}
		}
		return n, token, nil
	})
	continued := false
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		text, end := bytes.CutSuffix(scanner.Bytes(), []byte{'\n'})
		change := Change{Continued: continued, NoNewline: noNewline}
		if end && !noNewline {
			text, change.CRLF = bytes.CutSuffix(text, []byte{'\r'})
		}
		if err := visit(text, change); err != nil {
			return err
		}
		continued = !end
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return scanner.Err()
}

// Keep the delimiter so walkLines can distinguish a line ending from a
// fragment boundary. Look ahead two bytes for CRLF at exactly 4096 bytes.
func fragmentLength(data []byte, atEOF bool) int {
	if i := bytes.IndexByte(data[:min(len(data), fragmentSize+2)], '\n'); i >= 0 &&
		(i <= fragmentSize || data[i-1] == '\r') {
		return i + 1
	}
	if len(data) > fragmentSize+1 || atEOF && len(data) > fragmentSize {
		return fragmentBoundary(data)
	}
	if atEOF {
		return len(data)
	}
	return 0
}

func fragmentBoundary[T []byte | string](data T) int {
	n := fragmentSize
	for n > fragmentSize-utf8.UTFMax+1 && !utf8.RuneStart(data[n]) {
		n--
	}
	return n
}
