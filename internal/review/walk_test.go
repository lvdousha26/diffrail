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
		Change{New: 3, Text: "extra"}, Change{Old: 6, Text: "old", Header: second, Hunk: true, NoNewline: true},
		Change{New: 7, Text: "new", NoNewline: true})
	tr.checkChanges("staged", tr.scan("staged")["code.go"],
		Change{Old: 2, Text: "before", Header: first, Hunk: true}, Change{New: 2, Text: "stage"})
	tr.checkChanges("unstaged", tr.scan("unstaged")["code.go"],
		Change{New: 3, Text: "extra", Header: "stage", Hunk: true}, Change{Old: 6, Text: "old", Header: second, Hunk: true, NoNewline: true},
		Change{New: 7, Text: "new", NoNewline: true})
	tr.checkChanges("all", all["new"], Change{New: 1, CRLF: true}, Change{New: 2, Text: "next"},
		Change{New: 3}, Change{New: 4, Text: "last", NoNewline: true})
	tr.checkChanges("all", all["empty"])
	if !all["empty"].HasStats() || !all["empty"].CanSummarize() || !all["code.go"].HasStats() {
		t.Fatal("expected text files with known line counts")
	}
}

func TestFileModes(t *testing.T) {
	tr := newTree(t)
	tr.write("script", "echo\n")
	tr.write("gone", "gone\n")
	tr.commit()
	tr.git("update-index", "--chmod=+x", "--", "script")
	tr.git("rm", "-q", "--", "gone")
	tr.write("added", "added\n")
	tr.git("add", "--", "added")
	tr.write("new", "new\n")
	staged := tr.scan("staged")
	check := func(f File, before, after string) {
		t.Helper()
		old, next := f.Modes()
		if old != before || next != after {
			t.Fatalf("%q modes: %q to %q, want %q to %q", f.Path, old, next, before, after)
		}
	}
	check(staged["script"], "100644", "100755")
	check(staged["gone"], "100644", "000000")
	check(staged["added"], "000000", "100644")
	check(tr.scan("all")["new"], "000000", "100644")
	check(File{Status: "?"}, "", "")
	check(File{header: ":100644 12389x"}, "", "")
	if workFileMode(0755) != "100755" {
		t.Fatal("executable untracked mode lost")
	}
	tr.checkChanges("staged", staged["script"])
}

func TestWalkLineEndings(t *testing.T) {
	tr := newTree(t)
	const marker = "\\ No newline at end of file"
	long := strings.Repeat("x", fragmentSize)
	tr.write("mixed", "old\r\nlast old")
	tr.write("long", long+"\r\n")
	tr.write("terminator", "same")
	tr.write("cr", "old\r")
	tr.commit()
	tr.write("mixed", "next\n\r\n"+marker+"\nlast new")
	tr.write("long", long)
	tr.write("terminator", "same\r\n")
	tr.write("new", long+"\r\n"+marker+"\n"+long+"end")
	tr.write("cr", long[1:]+long+"\r")
	files := tr.scan("all")
	tr.checkChanges("all", files["mixed"],
		Change{Old: 1, Text: "old", Hunk: true, CRLF: true},
		Change{Old: 2, Text: "last old", NoNewline: true},
		Change{New: 1, Text: "next"}, Change{New: 2, CRLF: true},
		Change{New: 3, Text: marker}, Change{New: 4, Text: "last new", NoNewline: true})
	tr.checkChanges("all", files["terminator"],
		Change{Old: 1, Text: "same", Hunk: true, NoNewline: true},
		Change{New: 1, Text: "same", CRLF: true})
	// The patch's +/- prefix uses one byte of the first fragment.
	tr.checkChanges("all", files["long"],
		Change{Old: 1, Text: long[1:], Hunk: true},
		Change{Old: 1, Text: "x", Continued: true, CRLF: true},
		Change{New: 1, Text: long[1:]},
		Change{New: 1, Text: "x", Continued: true, NoNewline: true})
	tr.checkChanges("all", files["new"],
		Change{New: 1, Text: long, CRLF: true}, Change{New: 2, Text: marker},
		Change{New: 3, Text: long}, Change{New: 3, Text: "end", Continued: true, NoNewline: true})
	tr.checkChanges("all", files["cr"],
		Change{Old: 1, Text: "old\r", Hunk: true, NoNewline: true},
		Change{New: 1, Text: long[1:]}, Change{New: 1, Text: long, Continued: true},
		Change{New: 1, Text: "\r", Continued: true, NoNewline: true})
}

func TestNoNewlineAcrossBuffers(t *testing.T) {
	// Place the start of the marker at different offsets in Scanner's
	// first buffer. It must never be delivered as a second change.
	for i := range len(noNewlineMarker) {
		body := strings.Repeat("a", fragmentSize-1-i)
		input := strings.NewReader(body + "\n" + noNewlineMarker)
		calls := 0
		err := walkLines(t.Context(), input, true, func(text []byte, c Change) error {
			calls++
			if string(text) != body || !c.NoNewline || c.CRLF || c.Continued {
				t.Fatalf("marker split at %d: got %d bytes and %+v", i, len(text), c)
			}
			return nil
		})
		if err != nil || calls != 1 {
			t.Fatalf("marker split at %d: %d calls, %v", i, calls, err)
		}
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
				if c.Old != 1 || c.New != 0 || c.Text != "before" || c.Continued || !c.Hunk || !c.NoNewline || c.CRLF {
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
			if c.CRLF != (next == lines+1 && offset == len(huge)) || c.NoNewline != (next == lines+3) {
				return fmt.Errorf("unexpected ending flags at line %d byte %d", next, offset)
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
	tr.checkChanges("staged", staged["tracked"], Change{Old: 1, Text: "base", Hunk: true, NoNewline: true}, Change{New: 1, Text: "stage", NoNewline: true})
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
