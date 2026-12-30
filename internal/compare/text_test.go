package compare

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/unified"
)

// Check both sides against real line numbers, including unchanged regions
// omitted from the patch. A count-only check would miss misplaced hunks.
func checkText(t *testing.T, path string, before, after *string) unified.File {
	t.Helper()
	f, err := Text(t.Context(), path, before, after)
	if err != nil {
		t.Fatal(err)
	}
	status := "M"
	switch {
	case before == after || before != nil && after != nil && *before == *after:
		status = ""
	case before == nil:
		status = "A"
	case after == nil:
		status = "D"
	}
	if f.Status != status || f.OldPath != "" || f.Binary || status != "" && (f.Path != path || f.Patch == "") {
		t.Fatalf("unexpected %q status/path %q %q", path, f.Status, f.Path)
	}
	rows := func(text *string) []string {
		var result []string
		if text != nil {
			for line := range strings.SplitAfterSeq(*text, "\n") {
				if line != "" {
					result = append(result, line)
				}
			}
		}
		return result
	}
	old, next := rows(before), rows(after)
	a, b, added, deleted := 0, 0, 0, 0
	for k := 0; k < len(f.Changes); {
		c := f.Changes[k]
		if c.Continued || (c.Old == 0) == (c.New == 0) {
			t.Fatalf("bad line at %d", k)
		}
		gap := c.Old - 1 - a
		if c.New != 0 {
			gap = c.New - 1 - b
		}
		if gap < 0 || gap+a > len(old) || gap+b > len(next) || !slices.Equal(old[a:a+gap], next[b:b+gap]) {
			t.Fatalf("lost lines before fragment %d at %d/%d", k, a, b)
		}
		if c.Hunk != (k == 0 || gap > 0) {
			t.Fatalf("wrong block boundary at fragment %d", k)
		}
		a += gap
		b += gap
		var raw strings.Builder
		for {
			part := f.Changes[k]
			if len(part.Text) > 4096 || !utf8.ValidString(part.Text) || part.Old != c.Old || part.New != c.New || part.Continued && part.Hunk {
				t.Fatalf("invalid fragment %d", k)
			}
			raw.WriteString(part.Text)
			k++
			if k == len(f.Changes) || !f.Changes[k].Continued {
				if part.CRLF {
					raw.WriteByte('\r')
				}
				if !part.NoNewline {
					raw.WriteByte('\n')
				}
				break
			}
			if part.CRLF || part.NoNewline {
				t.Fatal("early terminator on a long line")
			}
		}
		if c.Old != 0 {
			if a >= len(old) || old[a] != raw.String() {
				t.Fatalf("incorrect deletion %d", a+1)
			}
			a++
			deleted++
		} else {
			if b >= len(next) || next[b] != raw.String() {
				t.Fatalf("incorrect insertion %d", b+1)
			}
			b++
			added++
		}
	}
	if !slices.Equal(old[a:], next[b:]) || f.Added != added || f.Deleted != deleted {
		t.Fatalf("wrong totals or unmatched suffix after %d/%d", a, b)
	}
	return f
}

func TestTextFileStates(t *testing.T) {
	const path = "目录/a \"文档\".txt"
	empty, text, same := "", "first\r\n\nlast", "first\r\n\nlast"
	for _, tc := range []struct{ old, next *string }{
		{nil, nil}, {&text, &same}, {&empty, &empty}, {nil, &empty}, {&empty, nil},
		{nil, &text}, {&text, nil}, {&empty, &text}, {&text, &empty},
	} {
		f := checkText(t, path, tc.old, tc.next)
		if f.Status == "" && f.Patch != "" {
			t.Fatal("unchanged input generated a patch")
		}
	}
}

func TestHunkContextAndOffsets(t *testing.T) {
	var lines strings.Builder
	for i := 1; i <= 21; i++ {
		fmt.Fprintf(&lines, "%02d\n", i)
	}
	old := lines.String()
	next := strings.NewReplacer("05\n", "five\nbonus\n", "07\n", "seven\n", "17\n", "").Replace(old)
	f := checkText(t, "x", &old, &next)
	want := "@@ -2,9 +2,10 @@\n 02\n 03\n 04\n-05\n+five\n+bonus\n 06\n-07\n+seven\n 08\n 09\n 10\n" +
		"@@ -14,7 +15,6 @@\n 14\n 15\n 16\n-17\n 18\n 19\n 20\n"
	if !strings.HasSuffix(f.Patch, want) {
		t.Fatalf("unexpected patch:\n%s", f.Patch)
	}
}

func TestMixedEndingsAndLongLines(t *testing.T) {
	long := strings.Repeat("界abc", 2050)
	old := "\ufeffbody\r\n" + long + "\r\n"
	next := "\ufeffbody\n" + long + "\r"
	f := checkText(t, "long", &old, &next)
	if f.Added != 2 || f.Deleted != 2 || len(f.Changes) < 6 {
		t.Fatal("expected two split replacements")
	}
}

func TestLargeSparseChanges(t *testing.T) {
	const n = 120_000
	var data strings.Builder
	for i := range n {
		data.WriteString(strconv.Itoa(i) + " enough text to cross the ordinary preview limit\n")
	}
	old := data.String()
	end := strings.LastIndexByte(old[:len(old)-1], '\n') + 1
	next := "inserted\n" + old[:end]
	f := checkText(t, "many", &old, &next)
	if f.Added != 1 || f.Deleted != 1 || f.Changes[0].New != 1 || f.Changes[1].Old != n || len(f.Patch) > 1024 {
		t.Fatal("scattered changes expanded to a large replacement")
	}
	duplicate := strings.Repeat("same\n", n)
	old = "first\n" + duplicate + "last"
	next = "FIRST\n" + duplicate + "LAST"
	f = checkText(t, "repeated", &old, &next)
	if f.Added != 2 || f.Deleted != 2 || len(f.Patch) > 256 {
		t.Fatal("lost repeated context")
	}
	// The first unique line also occurs near the end on the other side.
	// A greedy first match would discard most of the valid alignment.
	old = "moved\n" + data.String()
	next = data.String() + "moved\n"
	f = checkText(t, "moved", &old, &next)
	if f.Added != 1 || f.Deleted != 1 || len(f.Patch) > 1024 {
		t.Fatal("crossing anchors replaced the whole document")
	}
}

func TestLimitsAndValidation(t *testing.T) {
	invalid := func(path, old, next string, want error) {
		t.Helper()
		f, err := Text(t.Context(), path, &old, &next)
		if !errors.Is(err, want) || f.Status != "" || f.Patch != "" {
			t.Fatalf("%s: got %v, want %v", path, err, want)
		}
	}
	invalid("x", "", "\x00", unified.ErrInvalid)
	invalid("x", "\xff", "", unified.ErrInvalid)
	invalid("../x", "", "line", unified.ErrInvalid)
	invalid("x\n+++ malicious", "", "line", unified.ErrInvalid)
	large := strings.Repeat("a", unified.MaxBytes+1)
	invalid("x", "", large, unified.ErrTooLarge)
	exact := large[:unified.MaxBytes]
	if _, err := Text(t.Context(), "x", &exact, &exact); err != nil {
		t.Fatalf("exact byte limit: %v", err)
	}
	invalid("x", "", exact, unified.ErrTooLarge) // the patch headers also take space
	invalid("x", "", strings.Repeat("\n", unified.MaxLines+1), unified.ErrTooLarge)
	tail := strings.Repeat("\n", unified.MaxLines-1)
	old, next := "old\n"+tail, "new\n"+tail
	if f, err := Text(t.Context(), "x", &old, &next); err != nil || f.Added != 1 || f.Deleted != 1 {
		t.Fatalf("exact line limit: %v", err)
	}
	// Each side fits, but their combined patch exceeds the line limit.
	invalid("x", strings.Repeat("a\n", unified.MaxLines/2), strings.Repeat("b\n", unified.MaxLines/2), unified.ErrTooLarge)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Text(ctx, "x", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func FuzzText(f *testing.F) {
	f.Add("a\na\nb\n", "b\na\na\n")
	f.Add("one\r\ntwo\nlast", "one\ntwo\nlast\n")
	f.Add("--- file\n", "+++ file\n\\ No newline at end of file\n")
	f.Fuzz(func(t *testing.T, old, next string) {
		if len(old)+len(next) > 64<<10 || !utf8.ValidString(old) || !utf8.ValidString(next) ||
			strings.IndexByte(old, 0) >= 0 || strings.IndexByte(next, 0) >= 0 {
			return
		}
		checkText(t, "x", &old, &next)
	})
}
