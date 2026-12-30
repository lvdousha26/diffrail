package review

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func staticTree(t *testing.T, kind string, files ...StaticFile) tree {
	t.Helper()
	// The display name is deliberately not a usable working directory.
	r, err := NewStatic("example.test/org/project #42", kind, files, 0)
	if err != nil {
		t.Fatal(err)
	}
	return tree{r, t}
}

func TestStaticPathLimit(t *testing.T) {
	if !ValidStaticPath(strings.Repeat("a", MaxPathBytes)) || ValidStaticPath(strings.Repeat("a", MaxPathBytes+1)) {
		t.Fatal("static path exceeds file request budget")
	}
}

func TestStaticImmutableSnapshot(t *testing.T) {
	t.Setenv("PATH", "")
	const patch = "diff --git a/before b/aux.go\n--- a/before\n+++ b/aux.go\n@@ -5 +8 @@ Run\n-old\n+new part\n"
	want := []Change{{Old: 5, Hunk: true, Header: "Run", Text: "old"}, {New: 8, Text: "new "}, {New: 8, Continued: true, Text: "part"}}
	in := []StaticFile{{Path: "aux.go", OldPath: "before", Status: "R", Patch: patch, Added: 1, Deleted: 1, Changes: slices.Clone(want)}}
	for _, kind := range []string{"patch", "pr", "compare"} {
		tr := staticTree(t, kind, in...)
		s, probe, err := tr.Refresh(t.Context(), "all", "")
		if err != nil || tr.Kind != kind || s.Kind != kind || tr.Dir != "example.test/org/project #42" || s.Head != "" || s.Branch != "" || len(s.Files) != 1 || probe == "" {
			t.Fatalf("static refresh: %+v %v", s, err)
		}
		f := s.Files[0]
		if f.Path != "aux.go" || f.OldPath != "before" || f.Status != "R" || f.Added != 1 || f.Deleted != 1 || f.Reading || f.Lines != 0 ||
			!f.CanSummarize() || !f.HasStats() || !tr.Current(f) || len(f.Revision) != 32 {
			t.Fatalf("incorrect metadata: %+v", f)
		}
		in[0].Changes[1].Text = "modified input"
		in[0].Patch = "modified preview"
		s.Files[0].Path = "modified output"
		if tr.Current(s.Files[0]) {
			t.Fatal("tampered file accepted")
		}
		if current, err := tr.Probe(t.Context()); err != nil || current != probe {
			t.Fatalf("probe: %q %v", current, err)
		}
		if same, next, err := tr.Refresh(t.Context(), "all", probe); err != nil || same.Files != nil || next != probe {
			t.Fatalf("unchanged snapshot: %+v %v", same, err)
		}
		if got := tr.scan("all")[f.Path]; got != f {
			t.Fatal("snapshot was mutable")
		}
		if got := tr.patch("all", f); got != patch {
			t.Fatalf("preview changed: %q", got)
		}
		tr.checkChanges("all", f, want...)
		if paths, err := tr.Committed(t.Context(), "", strings.Repeat("a", 40), []string{f.Path}); err != nil || len(paths) > 0 {
			t.Fatalf("static sources have no commits: %v %v", paths, err)
		}
		in[0].Changes[1].Text = want[1].Text
		in[0].Patch = patch
	}
}

func TestStaticReadingAndWelcome(t *testing.T) {
	t.Setenv("PATH", "")
	const patch = "@@ -0,0 +1,2 @@\n+first\n+second"
	for _, kind := range []string{"project", "document"} {
		in := StaticFile{Path: "章节/正文.md", Status: "A", Patch: patch, Added: 2, Changes: []Change{
			{New: 1, Text: "first", Header: "Intro", Hunk: true}, {New: 2, Text: "second", NoNewline: true}}}
		r, err := NewStatic("docs", kind, []StaticFile{in}, 7)
		if err != nil {
			t.Fatal(err)
		}
		tr := tree{r, t}
		s, err := tr.Scan(t.Context(), "all")
		if err != nil || s.Skipped != 7 || len(s.Files) != 1 {
			t.Fatalf("reading: %+v %v", s, err)
		}
		f := s.Files[0]
		if !f.Reading || f.Status != "S" || f.Lines != 2 || f.Added+f.Deleted != 0 || !f.HasStats() || !f.CanSummarize() {
			t.Fatalf("shown as an edit: %+v", f)
		}
		data, err := json.Marshal(s)
		if err != nil || strings.Contains(string(data), "first") || !strings.Contains(string(data), `"reading":true`) ||
			!strings.Contains(string(data), `"lines":2`) || !strings.Contains(string(data), `"skipped":7`) {
			t.Fatalf("unexpected JSON: %q %v", data, err)
		}
		if tr.patch("all", f) != patch {
			t.Fatal("reading preview must retain the original patch structure")
		}
		tr.checkChanges("all", f, in.Changes...)
	}
	tr := staticTree(t, "welcome")
	empty, err := tr.Scan(t.Context(), "all")
	if err != nil || empty.Kind != "welcome" || empty.Files == nil || len(empty.Files) != 0 {
		t.Fatalf("empty snapshot: %+v %v", empty, err)
	}
	data, err := json.Marshal(empty)
	if err != nil || strings.Contains(string(data), "skipped") || !strings.Contains(string(data), `"files":[]`) {
		t.Fatalf("welcome JSON: %s %v", data, err)
	}
}

func TestStaticRevisionUsesOnlyFileContent(t *testing.T) {
	a := StaticFile{Path: "a", Status: "A", Patch: "after", Added: 1, Changes: []Change{{New: 1, Text: "after"}}}
	b := a
	b.Path = "b"
	tr := staticTree(t, "compare", a, b)
	files := tr.scan("all")
	if files["a"].Revision == files["b"].Revision {
		t.Fatal("different paths collided")
	}
	b.Patch = "changed"
	updated := staticTree(t, "compare", a, b)
	next := updated.scan("all")
	if files["a"].Revision != next["a"].Revision || files["b"].Revision == next["b"].Revision || updated.Current(files["b"]) {
		t.Fatal("revision invalidation did not follow the edited file")
	}
	updated.rejectChanges("all", files["b"], ErrStale)
	if got, err := updated.Patch(t.Context(), "all", files["b"], 3); got != "" || !errors.Is(err, ErrStale) {
		t.Fatalf("stale preview: %q %v", got, err)
	}
	b.Changes = []Change{{New: 1, Text: "replaced"}}
	last := staticTree(t, "compare", b)
	if last.scan("all")["b"].Revision == next["b"].Revision {
		t.Fatal("updated input records were not detected")
	}
	git := tree{&Repo{Dir: "no working directory"}, t}
	git.rejectChanges("all", files["a"], ErrStale)
	if git.Current(files["a"]) {
		t.Fatal("static file accepted in a working tree")
	}
}

func TestStaticPreviewLimitAndLongLines(t *testing.T) {
	text := strings.Repeat("调度功能", maxPatch/12+1)
	tr := staticTree(t, "document", StaticFile{Path: "long", Patch: text, Added: 1,
		Changes: []Change{{Hunk: true, Header: "Start", New: 1, Text: text, NoNewline: true}}})
	f := tr.scan("all")["long"]
	if got, err := tr.Patch(t.Context(), "all", f, 3); got != "" || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("large preview: %d bytes %v", len(got), err)
	}
	bytes := 0
	err := tr.WalkChanges(t.Context(), "all", f, func(c Change) error {
		last := bytes+len(c.Text) == len(text)
		if c.New != 1 || c.Old != 0 || len(c.Text) > fragmentSize || !utf8.ValidString(c.Text) || !strings.HasPrefix(text[bytes:], c.Text) ||
			c.Continued != (bytes > 0) || c.Hunk != (bytes == 0) || (c.Header == "Start") != (bytes == 0) || c.NoNewline != last {
			t.Fatalf("incorrect long row at byte %d", bytes)
		}
		bytes += len(c.Text)
		return nil
	})
	if err != nil || bytes != len(text) {
		t.Fatalf("received %d bytes: %v", bytes, err)
	}
}

func TestStaticGuards(t *testing.T) {
	tr := staticTree(t, "patch", StaticFile{Path: "a", Status: "A", Added: 2, Changes: []Change{{New: 1}, {New: 2}}},
		StaticFile{Path: "b", Status: "M", Patch: "binary", Binary: true})
	files := tr.scan("all")
	f := files["a"]
	if files["b"].HasStats() || files["b"].CanSummarize() {
		t.Fatal("binary treated as text")
	}
	tr.rejectChanges("all", files["b"], ErrNotText)
	for _, mode := range []string{"staged", "unstaged", "other", ""} {
		if _, err := tr.Scan(t.Context(), mode); err == nil {
			t.Fatalf("scan with mode %s", mode)
		}
		if _, err := tr.Patch(t.Context(), mode, f, 3); err == nil {
			t.Fatalf("patch with mode %s", mode)
		}
		if err := tr.WalkChanges(t.Context(), mode, f, func(Change) error { return nil }); err == nil {
			t.Fatalf("changes with mode %s", mode)
		}
	}
	if _, err := tr.Patch(t.Context(), "all", f, -1); err == nil {
		t.Fatal("negative context accepted")
	}
	stop := errors.New("stop")
	if err := tr.WalkChanges(t.Context(), "all", f, func(Change) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	err := tr.WalkChanges(ctx, "all", f, func(Change) error { n++; cancel(); return nil })
	if !errors.Is(err, context.Canceled) || n != 1 {
		t.Fatalf("visited %d rows: %v", n, err)
	}
	if _, err := tr.Scan(ctx, "all"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := tr.Patch(ctx, "all", f, 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestStaticInputValidation(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../a", "a/../b", "C:/unsafe", `a\b`, "a/.git./config", "git~1/x", "a\x00b", "a\nb", "\u202e.go", "\xff"} {
		if ValidStaticPath(bad) {
			t.Fatalf("accepted path %q", bad)
		}
	}
	a := StaticFile{Path: "a", Status: "M"}
	for _, in := range [][]StaticFile{{a, a}, {{Path: "a", Status: "R", OldPath: "../b"}}, {{Path: "a", Status: "other"}}, {{Path: "a", Status: "M", Added: -1}},
		{{Path: "a", Status: "M", Patch: "\xff"}}, {{Path: "a", Status: "M", Changes: []Change{{New: 1, Text: "\x00"}}}},
		{{Path: "a", Status: "M", Changes: []Change{{New: 1, Continued: true}}}}, {{Path: "a", Status: "M", Changes: []Change{{New: 1, Old: 1}}}}} {
		if r, err := NewStatic("source", "patch", in, 0); r != nil || err == nil {
			t.Fatalf("accepted malformed source: %+v", in)
		}
	}
	if _, err := NewStatic("x", "git", nil, 0); err == nil {
		t.Fatal("unknown source kind accepted")
	}
	if _, err := NewStatic("x", "patch", nil, -1); err == nil {
		t.Fatal("negative skip count accepted")
	}
}

func TestStaticModes(t *testing.T) {
	const header = "diff --git a/item b/item\n"
	for _, tc := range []struct {
		status, metadata, old, next string
		eligible                    bool
	}{
		{"A", "new file mode 100644", "000000", "100644", true},
		{"D", "deleted file mode 100755", "100755", "000000", true},
		{"M", "old mode 100644\r\nnew mode 100755\r\n", "100644", "100755", true},
		{"M", "index 0000..9999 160000", "160000", "160000", false},
		{"A", "new file mode 120000", "000000", "120000", false},
		{"M", "--- a/item\n+++ b/item\n@@ -0,0 +1 @@\n+new file mode 120000", "", "", true},
	} {
		tr := staticTree(t, "patch", StaticFile{Path: "item", Status: tc.status, Patch: header + tc.metadata})
		f := tr.scan("all")["item"]
		old, next := f.Modes()
		if old != tc.old || next != tc.next || f.CanSummarize() != tc.eligible {
			t.Fatalf("mode metadata %q: %s -> %s, eligible=%v", tc.metadata, old, next, f.CanSummarize())
		}
	}
}

func TestStaticConcurrentReads(t *testing.T) {
	r := staticTree(t, "patch", StaticFile{Path: "a", Status: "A", Patch: "+one", Added: 1, Changes: []Change{{New: 1, Text: "one"}}}).Repo
	for range 8 {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()
			tr := tree{r, t}
			s, err := tr.Scan(t.Context(), "all")
			if err != nil || len(s.Files) != 1 {
				t.Fatalf("scan: %v", err)
			}
			f := s.Files[0]
			s.Files[0] = File{}
			tr.patch("all", f, "+one")
			tr.checkChanges("all", f, Change{New: 1, Text: "one"})
		})
	}
}

func BenchmarkStaticDocument(b *testing.B) {
	const rows = 100_000
	const text = "func process(item Item) error { return handle(item) }"
	input := StaticFile{Path: "large.go", Status: "A", Patch: strings.Repeat("+"+text+"\n", rows), Added: rows, Changes: make([]Change, rows)}
	for i := range input.Changes {
		input.Changes[i] = Change{New: i + 1, Text: text}
	}
	b.SetBytes(int64(len(input.Patch)))
	for b.Loop() {
		if _, err := NewStatic("project", "project", []StaticFile{input}, 0); err != nil {
			b.Fatal(err)
		}
	}
}
