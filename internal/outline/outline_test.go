package outline

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/review"
)

func fixtureGit(t testing.TB, r *review.Repo) func(...string) {
	return func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = r.Dir
		cmd.Env = slices.DeleteFunc(os.Environ(), func(s string) bool {
			return strings.HasPrefix(strings.ToUpper(s), "GIT_")
		})
		cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

// Use production snapshots so file identities, Git hunk boundaries and
// zero-context line numbers all participate in the round trip.
func fixture(t testing.TB, base, work map[string]string) (*review.Repo, Scope) {
	t.Helper()
	r := &review.Repo{Dir: t.TempDir()}
	git := fixtureGit(t, r)
	write := func(files map[string]string) {
		t.Helper()
		for path, text := range files {
			if err := os.WriteFile(filepath.Join(r.Dir, path), []byte(text), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	git("init", "-q", "--template=")
	git("config", "core.autocrlf", "false")
	if len(base) > 0 {
		write(base)
		git("add", ".")
		git("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-qm", "base")
	}
	write(work)
	s, err := r.Scan(t.Context(), "all")
	if err != nil || len(s.Files) != len(work) {
		t.Fatalf("scan: got %d changes: %v", len(s.Files), err)
	}
	return r, Scope{Files: s.Files}
}

func prepare(t *testing.T, r *review.Repo, s Scope) Plan {
	t.Helper()
	p, err := Prepare(t.Context(), r, "all", s)
	if err != nil || len(p) == 0 || len(p) > 12 {
		t.Fatalf("prepare: %d candidates: %v", len(p), err)
	}
	return p
}

func pageAt(t *testing.T, r *review.Repo, s Scope, file, page int) Page {
	t.Helper()
	src, err := Source(t.Context(), r, "all", s, file, page)
	if err != nil || src.Path != s.Files[file].Path || src.Files != len(s.Files) || src.Pages <= page || len(src.Lines) == 0 {
		t.Fatalf("file %d page %d: path=%s files=%d pages=%d lines=%d: %v", file, page, src.Path, src.Files, src.Pages, len(src.Lines), err)
	}
	return src
}

func TestLargeDiffOutline(t *testing.T) {
	const lines = 100_007
	row := func(i int) string { return fmt.Sprintf("entry %06d: collect every change in source order", i) }
	var data strings.Builder
	for i := 1; i <= lines; i++ {
		data.WriteString(row(i))
		data.WriteByte('\n')
	}
	r, s := fixture(t, nil, map[string]string{"large.txt": data.String()})
	if _, err := r.Patch(t.Context(), "all", s.Files[0], 0); !errors.Is(err, review.ErrTooLarge) {
		t.Fatalf("fixture should exceed the preview limit: %v", err)
	}
	p := prepare(t, r, s)
	items := p.Items()
	middle := false
	next := 1
	var focus Scope
	for i, item := range items {
		child, d := p.Combine([]int{i + 1})
		last := next + d.Added - 1
		if item.ID != i+1 || len(item.Evidence) > sampleBytes || d.New != next || d.Added < 1 || d.Deleted != 0 ||
			!strings.Contains(item.Evidence, row(next)) || !strings.Contains(item.Evidence, row(last)) {
			t.Fatalf("invalid sample %d for lines %d..%d: %+v", i, next, last, d)
		}
		if next > lines/3 && next < 2*lines/3 {
			middle = true
		}
		if next <= lines/2 && last >= lines/2 {
			if !item.Partial || !d.Partial || !d.Expandable {
				t.Fatal("large range presented as complete")
			}
			focus = child
		}
		next = last + 1
	}
	if !middle || next != lines+1 || len(focus.Files) != 1 {
		t.Fatalf("sample gaps: middle=%t end=%d", middle, next-1)
	}
	// Follow one interior change down to its actual source, never using
	// the ordinary preview or handing the entire file to a single request.
	for range 12 {
		p := prepare(t, r, focus)
		for i := range p {
			child, d := p.Combine([]int{i + 1})
			if d.New > lines/2 || d.New+d.Added <= lines/2 {
				continue
			}
			if d.Expandable {
				focus = child
				break
			}
			src := pageAt(t, r, child, 0, 0)
			for _, line := range src.Lines {
				if line.New == lines/2 && line.Text == row(lines/2) {
					return
				}
			}
			t.Fatal("interior change lost at leaf")
		}
	}
	t.Fatal("a middle change never reached a leaf")
}

func BenchmarkLargeOutline(b *testing.B) {
	for _, rows := range []int{100_000, 3000} {
		b.Run(fmt.Sprintf("%d-rows", rows), func(b *testing.B) {
			line := strings.Repeat("change ", 5_000_000/(7*rows)) + "\n"
			text := strings.Repeat(line, rows)
			r, s := fixture(b, nil, map[string]string{"large.txt": text})
			b.SetBytes(int64(len(text)))
			for b.Loop() {
				p, err := Prepare(b.Context(), r, "all", s)
				if err != nil || len(p.Items()) == 0 {
					b.Fatalf("outline failed: %v", err)
				}
			}
		})
	}
}

func TestRedactBeforeClipping(t *testing.T) {
	const marker = "end of change"
	word := "敏感片段"
	long := "password = \"" + strings.Repeat(word, 140) + "\" // " + marker
	r, s := fixture(t, nil, map[string]string{
		"a": strings.Repeat("ordinary\n", 2000) + long,
		"b": long,
	})
	for _, scope := range []Scope{s, {Files: s.Files[:1]}} {
		p := prepare(t, r, scope)
		items := p.Items()
		for _, item := range items {
			if len(item.Evidence) > sampleBytes || strings.Contains(item.Evidence, word) {
				t.Fatalf("unsafe or oversized excerpt for %q", item.Label)
			}
		}
		evidence := items[len(items)-1].Evidence
		if !strings.Contains(evidence, marker) || !strings.Contains(evidence, redacted) {
			t.Fatal("tail marker or redaction lost")
		}
	}
	if got := pageAt(t, r, s, 1, 0).Lines[0].Text; got != long {
		t.Fatal("local text was altered")
	}
}

func TestCredentialSpanningFragments(t *testing.T) {
	word := "sensitive-value"
	long := "password = \"" + strings.Repeat(word, 900) + "\""
	r, s := fixture(t, nil, map[string]string{"long": long + "\nordinary line"})
	p := prepare(t, r, s)
	items := p.Items()
	if len(items) < 2 || !strings.Contains(items[len(items)-1].Evidence, "ordinary line") {
		t.Fatal("lost the line following a long credential")
	}
	for i, item := range items {
		if strings.Contains(item.Evidence, word) {
			t.Fatalf("credential fragment %d was exposed", i)
		}
		// A nested scope may start well after the original field name.
		child, _ := p.Combine([]int{i + 1})
		for _, part := range prepare(t, r, child).Items() {
			if strings.Contains(part.Evidence, word) {
				t.Fatalf("drill-down exposed fragment %d", i)
			}
		}
	}
	var original strings.Builder
	src := pageAt(t, r, s, 0, 0)
	if len(src.Lines) < 4 {
		t.Fatal("fixture needs several continuation records")
	}
	for _, line := range src.Lines {
		if line.New == 1 {
			original.WriteString(line.Text)
		}
	}
	if original.String() != long {
		t.Fatal("model filtering changed local line contents")
	}
}

func TestSmallFileKeepsEveryHunk(t *testing.T) {
	code := func(prefix string) string {
		return prefix + "first\nsame\n" + prefix + "middle\nsame\n" + prefix + "last\n"
	}
	r, s := fixture(t, map[string]string{"a": code("old-")}, map[string]string{"a": code("new-"), "b": "other"})
	p := prepare(t, r, s)
	child, d := p.Combine([]int{1})
	item := p.Items()[0]
	if d.Partial || item.Partial || !d.Expandable || d.Added != 3 || d.Deleted != 3 || len(prepare(t, r, child)) != 3 {
		t.Fatalf("wrong hunk coverage: %+v", d)
	}
	for _, word := range []string{"first", "middle", "last"} {
		if !strings.Contains(item.Evidence, "old-"+word) || !strings.Contains(item.Evidence, "new-"+word) {
			t.Fatalf("missing hunk %s", word)
		}
	}
}

func TestReplaceUnreadableRepresentative(t *testing.T) {
	work := map[string]string{"z-unreadable": "must not appear\nbroken\xff"}
	for i := range maxItems {
		work[fmt.Sprintf("part-%02d", i)] = "eligible"
	}
	r, s := fixture(t, nil, work)
	p := prepare(t, r, s)
	last := len(p)
	child, d := p.Combine([]int{last})
	item := p.Items()[last-1]
	if d.Files != 1 || d.Added != 1 || d.Partial || d.Expandable || !strings.Contains(item.Evidence, "eligible") || strings.Contains(item.Label, "unreadable") {
		t.Fatalf("invalid replacement: %+v", d)
	}
	if pageAt(t, r, child, 0, 0).Lines[0].Text != "eligible" || s.Files[len(s.Files)-1].Path != "z-unreadable" {
		t.Fatal("scope mutation or unreadable child")
	}
	page, err := Source(t.Context(), r, "all", s, len(s.Files)-1, 0)
	if err != nil || !page.Unavailable || page.Total != 0 || len(page.Lines) != 0 || page.Files != len(s.Files) {
		t.Fatalf("unreadable page unavailable or leaked a prefix: %v", err)
	}
}

func TestProbeLimitKeepsUnseenFiles(t *testing.T) {
	work := map[string]string{}
	for i := range maxItems {
		for j := range maxProbes {
			work[fmt.Sprintf("part-%02d-%d", i, j)] = "unreadable\n\xff"
		}
		work[fmt.Sprintf("part-%02d-text", i)] = "visible"
	}
	r, s := fixture(t, nil, work)
	p := prepare(t, r, s)
	if len(p) != maxItems {
		t.Fatalf("lost unexamined paths: %d groups", len(p))
	}
	var invalid Scope
	for i, item := range p.Items() {
		child, d := p.Combine([]int{i + 1})
		if !item.Partial || item.Evidence != "" || !strings.Contains(item.Label, "No code sampled") ||
			d.Files != 1 || d.Added != 1 || !d.Expandable || !d.Partial || d.Path != fmt.Sprintf("part-%02d-text", i) {
			t.Fatalf("wrong metadata-only group: %+v", d)
		}
		next := prepare(t, r, child).Items()
		if len(next) != 1 || !strings.Contains(next[0].Evidence, "visible") || next[0].Partial {
			t.Fatal("unexamined file unreachable")
		}
		first := i * (maxProbes + 1)
		invalid.Files = append(invalid.Files, s.Files[first:first+maxProbes]...)
	}
	if _, err := Prepare(t.Context(), r, "all", invalid); !errors.Is(err, ErrEmpty) {
		t.Fatalf("all probed files invalid: %v", err)
	}
}

func TestNoncontiguousHunks(t *testing.T) {
	const rows = 17 // Two replacements span a 64-record page boundary.
	code := func(prefix string) map[string]string {
		var body strings.Builder
		for _, name := range []string{"first", "excluded", "last"} {
			fmt.Fprintf(&body, "func %s() {\n", name)
			for range rows {
				fmt.Fprintln(&body, prefix, name)
			}
			body.WriteString("}\n\n")
		}
		return map[string]string{"code.go": body.String()}
	}
	r, s := fixture(t, code("old"), code("new"))
	p := prepare(t, r, s)
	if len(p) != 3 {
		t.Fatalf("got %d hunks, want 3", len(p))
	}
	child, d := p.Combine([]int{3, 1})
	if !slices.Equal(child.Ranges(), [][4]int{{2, 18, 2, 18}, {42, 58, 42, 58}}) {
		t.Fatalf("ranges must skip the unselected hunk: %v", child.Ranges())
	}
	if d.Files != 1 || d.Added != 2*rows || d.Deleted != 2*rows || d.Old != 2 || !d.Expandable {
		t.Fatalf("incorrect group: %+v", d)
	}
	n := 0
	for page := 0; ; page++ {
		src := pageAt(t, r, child, 0, page)
		if src.Total != 4*rows || src.Pages != 2 || len(src.Lines) > pageSize {
			t.Fatalf("unexpected page %d of %d for %d records", page, src.Pages, src.Total)
		}
		for _, line := range src.Lines {
			name, offset := "first", 2
			if n >= 2*rows {
				name, offset = "last", 2+2*(rows+3)
			}
			want := offset + n%rows
			if n%(2*rows) < rows {
				if line.Old != want || line.New != 0 || line.Text != "old "+name {
					t.Fatalf("deletion %d: %+v", n, line)
				}
			} else if line.New != want || line.Old != 0 || line.Text != "new "+name {
				t.Fatalf("addition %d: %+v", n, line)
			}
			n++
		}
		if page+1 == src.Pages {
			break
		}
	}
	parts := prepare(t, r, child).Items()
	if n != 4*rows || len(parts) != 2 || !strings.Contains(parts[0].Evidence, "old first") || !strings.Contains(parts[1].Evidence, "new last") {
		t.Fatalf("round trip: %d lines, %d parts", n, len(parts))
	}
	for _, part := range parts {
		if strings.Contains(part.Evidence, "excluded") {
			t.Fatal("unrelated hunk exposed on drill-down")
		}
	}
}

func TestRecursiveFileGroups(t *testing.T) {
	work := make(map[string]string)
	for i := range 29 {
		name := fmt.Sprintf("part-%02d.txt", i)
		work[name] = "content of " + name
	}
	r, s := fixture(t, nil, work)
	var inspect func(Scope, int)
	inspect = func(s Scope, depth int) {
		t.Helper()
		if depth > 10 {
			t.Fatal("file grouping never reached leaves")
		}
		p := prepare(t, r, s)
		// Assign alternating candidates in reverse order, like a model that
		// groups related changes independently of their path.
		var groups [2][]int
		for i := len(p); i > 0; i-- {
			groups[i%2] = append(groups[i%2], i)
		}
		for _, ids := range groups {
			if len(ids) == 0 {
				continue
			}
			child, d := p.Combine(ids)
			if d.Files != len(child.Files) || d.Added != d.Files || d.Deleted != 0 || d.Expandable != (d.Files > 1) {
				t.Fatalf("file group: %+v", d)
			}
			if d.Expandable {
				inspect(child, depth+1)
				continue
			}
			src := pageAt(t, r, child, 0, 0)
			if src.Total != 1 || src.Lines[0].Text != work[src.Path] || src.Path != d.Path {
				t.Fatalf("missing, repeated or misdirected file %s", src.Path)
			}
			delete(work, src.Path)
		}
	}
	inspect(s, 0)
	if len(work) > 0 {
		t.Fatalf("unassigned files: %v", work)
	}
}

func TestLongLineFragments(t *testing.T) {
	text := strings.Repeat("界面变化 ", 2000) + "end"
	r, s := fixture(t, nil, map[string]string{"long.txt": text})
	p := prepare(t, r, s)
	var got strings.Builder
	added := 0
	for i, item := range p.Items() {
		if !utf8.ValidString(item.Evidence) || len(item.Evidence) > sampleBytes || !strings.Contains(item.Evidence, "界面变化") {
			t.Fatalf("bad sample %d", i)
		}
		child, d := p.Combine([]int{i + 1})
		added += d.Added
		for _, line := range pageAt(t, r, child, 0, 0).Lines {
			if line.New != 1 || line.Continued != (got.Len() > 0) {
				t.Fatalf("wrong continuation at byte %d", got.Len())
			}
			got.WriteString(line.Text)
		}
	}
	if added != 1 || got.String() != text {
		t.Fatalf("reconstructed %d lines, %d bytes", added, got.Len())
	}
}

func TestLargeUntrackedFileStats(t *testing.T) {
	// In the last pair of files only the smaller one has known line
	// counts at scan time. Avoid presenting an unknown count as zero.
	const rows = 1 << 16
	work := map[string]string{"z.txt": strings.Repeat(strings.Repeat("wide ", 13)+"\n", rows)}
	for i := range maxItems {
		work[fmt.Sprintf("a%02d", i)] = "small"
	}
	r, s := fixture(t, nil, work)
	p := prepare(t, r, s)
	child, d := p.Combine([]int{len(p)})
	if d.Files != 2 || !d.Incomplete || !d.Partial || !d.Expandable {
		t.Fatalf("unknown counts not marked: %+v", d)
	}
	src := pageAt(t, r, child, 1, 0)
	if src.Path != "z.txt" || src.Total != rows {
		t.Fatalf("wrong second file: %s (%d lines)", src.Path, src.Total)
	}
	parts := prepare(t, r, child)
	_, resolved := parts.Combine([]int{len(parts)})
	if resolved.Path != src.Path || resolved.Added != rows || resolved.Incomplete {
		t.Fatalf("wrong counts after streaming: %+v", resolved)
	}
}

func TestRejectLateEncodingError(t *testing.T) {
	// Neither the initial samples nor an already filled first page may
	// escape after a failure near the end of the file.
	r, s := fixture(t, nil, map[string]string{"bad.txt": strings.Repeat("valid\n", 200) + "\xff"})
	if p, err := Prepare(t.Context(), r, "all", s); !errors.Is(err, review.ErrNotText) || len(p) != 0 {
		t.Fatalf("invalid text produced %d samples: %v", len(p), err)
	}
	if src, err := Source(t.Context(), r, "all", s, 0, 0); !errors.Is(err, review.ErrNotText) || len(src.Lines) != 0 {
		t.Fatalf("invalid text exposed %d records: %v", len(src.Lines), err)
	}
}

func TestOutlineGuards(t *testing.T) {
	r, s := fixture(t, nil, map[string]string{"change.txt": "original"})
	if _, err := Prepare(t.Context(), r, "all", Scope{}); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty scope: %v", err)
	}
	for _, index := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}, {0, math.MaxInt}} {
		if _, err := Source(t.Context(), r, "all", s, index[0], index[1]); !errors.Is(err, ErrPage) {
			t.Fatalf("accepted invalid source index %v", index)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Prepare(ctx, r, "all", s); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "change.txt"), []byte("replaced after scan"), 0644); err != nil {
		t.Fatal(err)
	}
	if p, err := Prepare(t.Context(), r, "all", s); !errors.Is(err, review.ErrStale) || len(p) > 0 {
		t.Fatalf("stale plan: %v", err)
	}
	if src, err := Source(t.Context(), r, "all", s, 0, 0); !errors.Is(err, review.ErrStale) || len(src.Lines) > 0 {
		t.Fatalf("stale source: %v", err)
	}
}
