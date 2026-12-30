package outline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/review"
)

func collectBlocks(t testing.TB, r *review.Repo, mode string, f review.File) []Block {
	t.Helper()
	var blocks []Block
	err := WalkBlocks(t.Context(), r, mode, f, func(b Block) error {
		if b.Item.Partial || b.Detail.Partial || b.Detail.Incomplete || b.Detail.Files != 1 ||
			b.Detail.Path != f.Path || len(b.Key) != 64 || !utf8.ValidString(b.Item.Evidence) ||
			!utf8.ValidString(b.Item.Label) || len(b.Item.Label)+len(b.Item.Evidence) > 12<<10 {
			t.Fatalf("invalid block of %s: %+v (%d bytes)", f.Path, b.Detail, len(b.Item.Evidence))
		}
		blocks = append(blocks, b)
		return nil
	})
	if err != nil || len(blocks) == 0 {
		t.Fatalf("%s: got %d blocks: %v", f.Path, len(blocks), err)
	}
	return blocks
}

func TestWalkBlocksFullCoverage(t *testing.T) {
	const row = "runJob(item) // process each entry exactly once"
	const guard = "if !allowed(user) { return ErrDenied }"
	const n = 50_000
	half := strings.Repeat(row+"\n", n)
	r, s := fixture(t, nil, map[string]string{"large.go": half + guard + "\n" + half})
	blocks := collectBlocks(t, r, "all", s.Files[0])
	next := 1
	for _, b := range blocks {
		lines := strings.Split(b.Item.Evidence, "\n")
		if b.Detail.New != next || b.Detail.Added != len(lines) || b.Detail.Deleted != 0 ||
			!slices.Equal(b.Scope.Ranges(), [][4]int{{0, 0, next, next + len(lines) - 1}}) ||
			b.Scope.spans[0].start != next-1 || b.Scope.spans[0].end != next-1+len(lines) {
			t.Fatalf("incorrect block at line %d: %+v, %v", next, b.Detail, b.Scope.spans)
		}
		for _, got := range lines {
			want := row
			if next == n+1 {
				want = guard
			}
			if got != "+"+want {
				t.Fatalf("unexpected input at line %d: %q", next, got)
			}
			next++
		}
	}
	if next != 2*n+2 {
		t.Fatalf("only %d rows sent", next-1)
	}
}

func TestWalkBlocksHunksAndDisjointSources(t *testing.T) {
	const name = "src.go"
	base := "a\nunchanged1\nb\nunchanged2\nc\n"
	changed := "first\nunchanged1\nsecond\nunchanged2\nthird\n"
	r, s := fixture(t, map[string]string{name: base}, map[string]string{name: changed, "z.go": "other\n"})
	blocks := collectBlocks(t, r, "all", s.Files[0])
	if len(blocks) != 3 {
		t.Fatalf("got %d blocks for three hunks", len(blocks))
	}
	for i, want := range []string{"-a\n+first", "-b\n+second", "-c\n+third"} {
		b := blocks[i]
		if b.Item.Evidence != want || b.Detail.Old != 2*i+1 || b.Detail.New != 2*i+1 || b.Detail.Added != 1 || b.Detail.Deleted != 1 {
			t.Fatalf("hunk %d: %+v %q", i, b.Detail, b.Item.Evidence)
		}
	}
	one, two, three := blocks[0].Scope, blocks[1].Scope, blocks[2].Scope
	z := collectBlocks(t, r, "all", s.Files[1])[0].Scope
	merged := MergeScopes([]Scope{three, z, one, three})
	if len(merged) != 2 || merged[0].Files[0].Path != name || merged[1].Files[0].Path != "z.go" ||
		!slices.Equal(merged[0].Ranges(), [][4]int{{1, 1, 1, 1}, {5, 5, 5, 5}}) {
		t.Fatalf("lost source order or gaps: %+v", merged)
	}
	p := pageAt(t, r, merged[0], 0, 0)
	if p.Total != 4 || p.Lines[1].Text != "first" || p.Lines[3].Text != "third" || p.Lines[3].New != 5 {
		t.Fatalf("disjoint source: %+v", p)
	}
	all := MergeScopes([]Scope{merged[0], two, one})
	if !slices.Equal(all[0].Ranges(), [][4]int{{1, 1, 1, 1}, {3, 3, 3, 3}, {5, 5, 5, 5}}) ||
		one.spans[0].end != 2 || merged[0].spans[0].end != 2 {
		t.Fatalf("coalescing changed original scopes: %v", all[0].spans)
	}
	for _, part := range MergeScopes([]Scope{three, s, two, z}) {
		if part.Ranges() != nil {
			t.Fatalf("whole file lost: %v", part.spans)
		}
	}

	// A separate edit above the final hunk shifts its source position.
	if err := os.WriteFile(filepath.Join(r.Dir, name), []byte("inserted\n"+changed), 0644); err != nil {
		t.Fatal(err)
	}
	updated, err := r.Scan(t.Context(), "all")
	if err != nil {
		t.Fatal(err)
	}
	shifted := collectBlocks(t, r, "all", updated.Files[0])
	last := shifted[len(shifted)-1]
	if last.Detail.New != 6 || last.Key != blocks[2].Key || shifted[0].Key == blocks[0].Key {
		t.Fatal("cache key did not follow the content")
	}
}

func TestWalkBlocksLongUTF8(t *testing.T) {
	text := strings.Repeat("调度任务(用户, 交付) ", 1600) + "checked()"
	r, s := fixture(t, nil, map[string]string{"long.go": text})
	blocks := collectBlocks(t, r, "all", s.Files[0])
	if len(blocks) < 3 {
		t.Fatalf("only %d blocks", len(blocks))
	}
	var supplied, local strings.Builder
	for i, b := range blocks {
		if b.Detail.New != 1 || !slices.Equal(b.Scope.Ranges(), [][4]int{{0, 0, 1, 1}}) || !strings.HasPrefix(b.Item.Evidence, "+") ||
			(i == 0 && b.Detail.Added != 1) || (i > 0 && (b.Detail.Added != 0 || !strings.Contains(b.Item.Label, "continuation"))) {
			t.Fatalf("invalid continuation %d: %s %+v", i, b.Item.Label, b.Detail)
		}
		supplied.WriteString(b.Item.Evidence[1:])
		for _, part := range pageAt(t, r, b.Scope, 0, 0).Lines {
			if part.New != 1 || part.Continued != (local.Len() > 0) {
				t.Fatalf("incorrect source at byte %d", local.Len())
			}
			local.WriteString(part.Text)
		}
	}
	if supplied.String() != text || local.String() != text || !strings.Contains(blocks[len(blocks)-1].Item.Label, "no final newline on +") {
		t.Fatalf("long line: got %d model, %d local, want %d", supplied.Len(), local.Len(), len(text))
	}
}

func TestRangesAcrossRecordBoundaries(t *testing.T) {
	const rows = 50
	r, s := fixture(t, map[string]string{"a": strings.Repeat("old\n", rows)},
		map[string]string{"a": strings.Repeat("new\n", rows)})
	if s.Ranges() != nil {
		t.Fatal("whole file must have nil ranges")
	}
	p := prepare(t, r, s)
	want := [][4]int{{1, 36, 0, 0}, {37, 50, 1, 22}, {0, 0, 23, 50}}
	if len(p) != len(want) {
		t.Fatalf("got %d parts", len(p))
	}
	for i, c := range p {
		if !slices.Equal(c.scope.Ranges(), want[i:i+1]) {
			t.Fatalf("part %d: %v", i, c.scope.Ranges())
		}
	}
	gaps := MergeScopes([]Scope{p[2].scope, p[0].scope, p[0].scope})
	if !slices.Equal(gaps[0].Ranges(), [][4]int{want[0], want[2]}) {
		t.Fatalf("selected an unrelated segment: %v", gaps[0].Ranges())
	}
	merged := MergeScopes([]Scope{p[1].scope, p[0].scope, p[2].scope, p[1].scope})
	joined := join(join(p[0], p[1]), p[2])
	full := collectBlocks(t, r, "all", s.Files[0])
	for _, scope := range []Scope{merged[0], joined.scope, full[0].Scope} {
		want := [][4]int{{1, rows, 1, rows}}
		got := scope.Ranges()
		if !slices.Equal(got, want) {
			t.Fatalf("merged intervals: %v", got)
		}
		got[0][0] = 999
		if !slices.Equal(scope.Ranges(), want) || pageAt(t, r, scope, 0, 0).Total != 2*rows {
			t.Fatal("caller modified the underlying source mapping")
		}
	}
}

func TestWalkBlocksLineEndings(t *testing.T) {
	r, s := fixture(t, map[string]string{"end.txt": "same\n", "mixed.txt": "same\n", "raw.txt": "same\r\n"},
		map[string]string{"end.txt": "same", "mixed.txt": "same\r\n", "new.txt": "a\r\nb\r\n", "raw.txt": "updated\r"})
	for _, f := range s.Files {
		b := collectBlocks(t, r, "all", f)[0]
		p := pageAt(t, r, b.Scope, 0, 0)
		var label, evidence string
		switch f.Path {
		case "end.txt":
			label, evidence = "no final newline on +", "-same\n+same"
			if !p.Lines[1].NoNewline || p.Lines[0].NoNewline {
				t.Fatal("final newline change absent locally")
			}
		case "mixed.txt":
			label, evidence = "mixed LF/CRLF", "-same\n+same\r"
			if !p.Lines[1].CRLF || p.Lines[0].CRLF {
				t.Fatal("CRLF change absent locally")
			}
		case "new.txt":
			label, evidence = "CRLF", "+a\n+b"
		case "raw.txt":
			label, evidence = "no final newline on +", "-same\n+updated\r"
		}
		if !strings.Contains(b.Item.Label, label) || b.Item.Evidence != evidence {
			t.Fatalf("line endings: %+v", b.Item)
		}
	}
}

func TestWalkBlocksMetadataAndSensitivePaths(t *testing.T) {
	r, _ := fixture(t, map[string]string{"previous.go": "renamed\n", "command.sh": "run\n", ".env": "ignored\n"}, nil)
	git := fixtureGit(t, r)
	git("mv", "previous.go", "current.go")
	git("mv", ".env", "config.txt")
	git("update-index", "--chmod=+x", "command.sh")
	if err := os.WriteFile(filepath.Join(r.Dir, "empty.txt"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	git("add", "empty.txt")
	s, err := r.Scan(t.Context(), "staged")
	if err != nil || len(s.Files) != 4 {
		t.Fatalf("staged metadata: %v %+v", err, s.Files)
	}
	for _, f := range s.Files {
		if f.Path == "config.txt" {
			err := WalkBlocks(t.Context(), r, "staged", f, func(Block) error { t.Fatal("sensitive rename emitted"); return nil })
			if !errors.Is(err, review.ErrNotText) || f.OldPath != ".env" {
				t.Fatalf("sensitive old path: %+v %v", f, err)
			}
			continue
		}
		want := map[string]string{"current.go": "from previous.go", "empty.txt": "000000 → 100644", "command.sh": "100644 → 100755"}[f.Path]
		blocks := collectBlocks(t, r, "staged", f)
		b := blocks[0]
		if want == "" || len(blocks) != 1 || b.Item.Evidence != "" || !strings.Contains(b.Item.Label, want) ||
			!strings.Contains(b.Item.Label, "no line changes") || b.Detail.Added+b.Detail.Deleted != 0 {
			t.Fatalf("metadata of %s: %+v", f.Path, b.Item)
		}
		p, err := Source(t.Context(), r, "staged", b.Scope, 0, 0)
		if err != nil || p.Pages != 1 || p.Total != 0 || p.Path != f.Path {
			t.Fatalf("metadata page: %+v %v", p, err)
		}
	}
}

func TestWalkBlocksPrivacy(t *testing.T) {
	const marker = "synthetic-value"
	split := func(left, right string) string {
		return strings.Repeat(" ", 4096-len(left)) + left + right + "\n"
	}
	text := "password=" + strings.Repeat(marker, 900) + "\n" +
		split("passw", "ord=\""+marker+"\"; keepGuard()") +
		split("password=", marker) +
		split("Authorization: Bear", "er "+marker) +
		split("sk-", marker) +
		"-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat(marker+"\n", 1000) +
		"-----END " + "PRIVATE KEY-----\nafterKey()\n"
	r, s := fixture(t, nil, map[string]string{".env": "ignored", "settings.go": text})
	for _, f := range s.Files {
		if f.Path == ".env" {
			err := WalkBlocks(t.Context(), r, "all", f, func(Block) error { t.Fatal("sensitive file emitted"); return nil })
			if !errors.Is(err, review.ErrNotText) {
				t.Fatalf("expected hidden path error, got %v", err)
			}
			continue
		}
		blocks := collectBlocks(t, r, "all", f)
		guard := false
		for _, b := range blocks {
			guard = guard || strings.Contains(b.Item.Evidence, "keepGuard()")
			if strings.Contains(b.Item.Label+b.Item.Evidence, marker) {
				t.Fatal("unredacted value in model input")
			}
		}
		if !guard || len(blocks) < 2 || !strings.Contains(blocks[0].Item.Evidence, redacted) ||
			!strings.Contains(blocks[len(blocks)-1].Item.Evidence, "+afterKey()") ||
			!strings.Contains(pageAt(t, r, blocks[0].Scope, 0, 0).Lines[0].Text, marker) {
			t.Fatal("masking must cross blocks while preserving unrelated code and local source")
		}
	}
}

func TestWalkBlocksRejectsPartialInput(t *testing.T) {
	r, s := fixture(t, nil, map[string]string{"late.go": strings.Repeat("good()\n", 5000) + "\xff"})
	f := s.Files[0]
	sentinel := errors.New("visitor stopped")
	n := 0
	visit := func(Block) error { n++; return nil }
	if err := WalkBlocks(t.Context(), r, "all", f, visit); !errors.Is(err, review.ErrNotText) || n == 0 {
		t.Fatalf("invalid suffix after %d blocks: %v", n, err)
	}
	err := WalkBlocks(t.Context(), r, "all", f, func(Block) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("visitor error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := WalkBlocks(ctx, r, "all", f, visit); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, f.Path), []byte("updated"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := WalkBlocks(t.Context(), r, "all", f, visit); !errors.Is(err, review.ErrStale) {
		t.Fatalf("stale file: %v", err)
	}
	if err := WalkBlocks(t.Context(), r, "all", f, nil); err == nil {
		t.Fatal("missing visitor accepted")
	}
}
