package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func (tr tree) checkChanges(mode string, file File, want ...Change) {
	tr.t.Helper()
	var got []Change
	err := tr.WalkChanges(tr.t.Context(), mode, file, func(c Change) error {
		got = append(got, c)
		return nil
	})
	if err != nil || !slices.Equal(got, want) {
		tr.t.Fatalf("%s %q: got %+v, %v, want %+v", mode, file.Path, got, err, want)
	}
}

func (tr tree) rejectChanges(mode string, file File, want error) {
	tr.t.Helper()
	err := tr.WalkChanges(tr.t.Context(), mode, file, func(Change) error {
		return errors.New("unexpected change")
	})
	if !errors.Is(err, want) {
		tr.t.Fatalf("%s %q: got %v, want %v", mode, file.Path, err, want)
	}
}

func TestWalkModesAndHunks(t *testing.T) {
	tr := newTree(t)
	const first = "func one() {"
	const second = "func two() {"
	code := func(a, b string) string {
		return first + "\n" + a + "\n}\n\n" + second + "\n" + b
	}
	tr.write("code.go", code("before", "old"))
	tr.commit()
	tr.write("code.go", code("stage", "old"))
	tr.git("add", "code.go")
	tr.write("code.go", code("stage\nextra", "new"))
	tr.write("new", "\r\nnext\n\nlast")
	tr.write("empty", "")
	all := tr.scan("all")
	tr.checkChanges("all", all["code.go"],
		Change{Old: 2, Text: "before", Header: first, Hunk: true}, Change{New: 2, Text: "stage"},
		Change{New: 3, Text: "extra"}, Change{Old: 6, Text: "old", Header: second, Hunk: true},
		Change{New: 7, Text: "new"})
	tr.checkChanges("staged", tr.scan("staged")["code.go"],
		Change{Old: 2, Text: "before", Header: first, Hunk: true}, Change{New: 2, Text: "stage"})
	tr.checkChanges("unstaged", tr.scan("unstaged")["code.go"],
		Change{New: 3, Text: "extra", Header: "stage", Hunk: true}, Change{Old: 6, Text: "old", Header: second, Hunk: true},
		Change{New: 7, Text: "new"})
	tr.checkChanges("all", all["new"], Change{New: 1}, Change{New: 2, Text: "next"},
		Change{New: 3}, Change{New: 4, Text: "last"})
	tr.checkChanges("all", all["empty"])
	if !all["empty"].HasStats() || !all["empty"].CanSummarize() || !all["code.go"].HasStats() {
		t.Fatal("expected text files with known line counts")
	}
}

func TestWalkLargeFiles(t *testing.T) {
	tr := newTree(t)
	tr.write("tracked", "before")
	tr.commit()
	const lines = 100_001
	huge := strings.Repeat("界a中", maxPatch/7+1)
	text := strings.Repeat("line\n", lines) + huge + "\r\n\nlast"
	tr.write("tracked", text)
	tr.write("untracked", text)
	files := tr.scan("all")
	for _, path := range []string{"tracked", "untracked"} {
		f := files[path]
		if !f.CanSummarize() || f.HasStats() != (path == "tracked") {
			t.Fatalf("wrong large file metadata for %s", path)
		}
		if _, err := tr.Patch(t.Context(), "all", f, 0); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%s: preview limit bypassed: %v", path, err)
		}
		old, next, offset := 0, 0, 0
		err := tr.WalkChanges(t.Context(), "all", f, func(c Change) error {
			if !utf8.ValidString(c.Text) || len(c.Text) > 4096 {
				return fmt.Errorf("invalid fragment at line %d", c.New)
			}
			if c.Old != 0 {
				old++
				if c.Old != 1 || c.New != 0 || c.Text != "before" || c.Continued || !c.Hunk {
					return errors.New("incorrect deletion")
				}
				return nil
			}
			if !c.Continued {
				next++
			}
			if c.New != next || c.Hunk || c.Continued != (next == lines+1 && offset > 0) {
				return fmt.Errorf("unexpected line %d or continuation %v at %d", c.New, c.Continued, next)
			}
			switch next {
			case lines + 1:
				if c.Text == "" || !strings.HasPrefix(huge[offset:], c.Text) {
					return fmt.Errorf("broken long line at byte %d", offset)
				}
				offset += len(c.Text)
			case lines + 2:
				if c.Text != "" {
					return errors.New("missing empty line")
				}
			case lines + 3:
				if c.Text != "last" {
					return errors.New("missing unterminated last line")
				}
			default:
				if c.Text != "line" {
					return fmt.Errorf("wrong text at %d", c.New)
				}
			}
			return nil
		})
		if err != nil || old != f.Deleted || next != lines+3 || offset != len(huge) {
			t.Fatalf("%s: old=%d new=%d long bytes=%d: %v", path, old, next, offset, err)
		}
	}
}

func TestWalkRejectsInvalidAndStale(t *testing.T) {
	tr := newTree(t)
	tr.write("tracked", "base")
	tr.write("image", "text")
	tr.commit()
	tr.write("tracked", "stage")
	tr.git("add", "tracked")
	tr.write("image", "\x00binary")
	tr.write("bad", "a\xff\n")
	tr.write("big", "\x00"+strings.Repeat("x", maxPatch))
	tr.write("fresh", "initial")
	all, staged := tr.scan("all"), tr.scan("staged")
	if all["image"].CanSummarize() || all["image"].HasStats() {
		t.Fatal("known binary advertised as text")
	}
	for _, name := range []string{"image", "bad", "big"} {
		tr.rejectChanges("all", all[name], ErrNotText)
	}
	tr.rejectChanges("all", staged["tracked"], ErrStale)
	tr.rejectChanges("all", File{Path: "fresh", Status: "?"}, ErrStale)
	tr.write("tracked", "different")
	tr.write("fresh", "changed content")
	tr.rejectChanges("all", all["tracked"], ErrStale)
	tr.rejectChanges("all", all["fresh"], ErrStale)
	tr.checkChanges("staged", staged["tracked"], Change{Old: 1, Text: "base", Hunk: true}, Change{New: 1, Text: "stage"})
	tr.git("add", "tracked")
	tr.rejectChanges("staged", staged["tracked"], ErrStale)
}

func TestWalkStop(t *testing.T) {
	tr := newTree(t)
	tr.write("tracked", "before")
	tr.commit()
	data := strings.Repeat("after\n", 100_000)
	tr.write("tracked", data)
	tr.write("untracked", data)
	for _, f := range tr.scan("all") {
		stop := errors.New("stop")
		err := tr.WalkChanges(t.Context(), "all", f, func(Change) error { return stop })
		if err != stop {
			t.Fatalf("%s: visitor error: %v", f.Path, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		err = tr.WalkChanges(ctx, "all", f, func(Change) error {
			calls++
			cancel()
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("%s: %d callbacks on cancel: %v", f.Path, calls, err)
		}
		changed := false
		err = tr.WalkChanges(t.Context(), "all", f, func(Change) error {
			if !changed {
				// Git may still have a memory mapping of this file, which
				// prevents truncation on Windows. Change its timestamp instead.
				changed = true
				past := time.Unix(1234567890, 0)
				return os.Chtimes(filepath.Join(tr.Dir, f.Path), past, past)
			}
			return nil
		})
		if !changed || !errors.Is(err, ErrStale) {
			t.Fatalf("%s: concurrent edit: %v", f.Path, err)
		}
	}
}

func TestWalkCrossingRenames(t *testing.T) {
	tr := newTree(t)
	left := strings.Repeat("from left\n", 16)
	right := strings.Repeat("from right\n", 16)
	tr.write("left", left)
	tr.write("right/source", right)
	tr.commit()
	tr.git("rm", "-qr", "--", "left", "right")
	tr.write("left/dest", right+"one\n")
	tr.write("right", left+"two\n")
	tr.git("add", "-A")
	for _, mode := range []string{"all", "staged"} {
		files := tr.scan(mode)
		if files["left/dest"].OldPath != "right/source" || files["right"].OldPath != "left" {
			t.Fatal("expected crossing renames")
		}
		tr.checkChanges(mode, files["left/dest"], Change{New: 17, Text: "one", Header: "from right", Hunk: true})
		tr.checkChanges(mode, files["right"], Change{New: 17, Text: "two", Header: "from left", Hunk: true})
	}
}
