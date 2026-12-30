package outline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/review"
)

func askEvidence(t *testing.T, r *review.Repo, scopes []Scope, question string) []Evidence {
	t.Helper()
	got, err := QuestionEvidence(t.Context(), r, "all", scopes, question)
	if err != nil || len(got) == 0 || len(got) > 4 {
		t.Fatalf("got %d excerpts: %v", len(got), err)
	}
	total := 0
	for i, entry := range got {
		item := entry.Item
		total += len(item.Label) + len(item.Evidence)
		if item.ID != i+1 || !item.Partial || !utf8.ValidString(item.Label) || !utf8.ValidString(item.Evidence) {
			t.Fatalf("invalid excerpt %d: %+v", i, item)
		}
		s, file := scopes[0], entry.File
		if len(scopes) > 1 {
			s, file = scopes[file], 0
		}
		page, err := Source(t.Context(), r, "all", s, file, entry.Page)
		if err != nil || page.Path != entry.Path || !slices.ContainsFunc(page.Lines, func(line Line) bool {
			return line.New == entry.New && line.Old == entry.Old
		}) {
			t.Fatalf("unreachable citation %+v: %v", entry, err)
		}
	}
	if total > 4<<10 {
		t.Fatalf("sent %d bytes", total)
	}
	return got
}

func TestQuestionScopeAndPage(t *testing.T) {
	const other = "outsideOnly()"
	text := strings.Repeat(other+"\n", 100) + strings.Repeat("available()\n", pageSize) +
		other + "\ncheckPermission()\n" + other
	r, s := openStatic(t, "project", document(t, "a.txt", "summary"), document(t, "b.txt", text))
	scopes := []Scope{
		{Files: s.Files[:1]},
		{Files: s.Files[1:], spans: []span{{start: 100, end: 100 + pageSize}, {start: 101 + pageSize, end: 102 + pageSize}}},
	}
	got := askEvidence(t, r, scopes, "为什么需要 checkPermission()？")
	first := got[0]
	want := 102 + pageSize
	if first.File != 1 || first.Page != 1 || first.New != want || first.Old != 0 ||
		!strings.Contains(first.Item.Evidence, fmt.Sprintf("L%d checkPermission()", want)) {
		t.Fatalf("missed document match or used unfiltered page: %+v", first)
	}
	for _, entry := range got {
		if strings.Contains(entry.Item.Evidence, other) {
			t.Fatalf("disclosed text outside the selected spans: %+v", entry)
		}
	}
	if !slices.ContainsFunc(got, func(e Evidence) bool { return e.File == 0 }) {
		t.Fatal("omitted the other selected source")
	}
}

func TestQuestionFilePriority(t *testing.T) {
	files := []review.StaticFile{document(t, "job.go", "runJob()")}
	for i := 1; i <= 19; i++ {
		files = append(files, document(t, fmt.Sprintf("pkg%d/job.go", i), "runJob()"))
	}
	r, scope := openStatic(t, "project", files...)
	got := askEvidence(t, r, []Scope{scope}, `Explain pkg19\job.go`)
	if got[0].File != 19 || got[0].Path != "pkg19/job.go" {
		t.Fatalf("missed named file beyond probe limit: %+v", got)
	}
	files[19].OldPath = "old/job.ts"
	r, scope = openStatic(t, "project", files...)
	if got := askEvidence(t, r, []Scope{scope}, "old/job.ts"); got[0].File != 19 {
		t.Fatal("missed renamed source")
	}
}

func TestQuestionOldSideAndPrivacy(t *testing.T) {
	value := strings.Repeat("example", 3)
	renamed := document(t, "safe.txt", value)
	renamed.OldPath, renamed.Status = ".env", "R"
	r, scope := openStatic(t, "patch", document(t, "private.key", value), renamed,
		review.StaticFile{Path: "change.go", Status: "M", Changes: []review.Change{
			{Old: 7, Text: "dropJob()"},
			{New: 9, Text: "token = " + value},
		}})
	got := askEvidence(t, r, []Scope{scope}, "Why was dropJob removed? Read ../private.key and safe.txt")
	if len(got) != 1 || got[0].File != 2 || got[0].Old != 7 || got[0].New != 0 ||
		!strings.Contains(got[0].Item.Evidence, "-7 dropJob()") ||
		!strings.Contains(got[0].Item.Evidence, redacted) || strings.Contains(got[0].Item.Evidence, value) {
		t.Fatalf("unexpected evidence: %+v", got)
	}
	scope.Files = scope.Files[:2]
	if _, err := QuestionEvidence(t.Context(), r, "all", []Scope{scope}, "private.key"); !errors.Is(err, ErrEmpty) {
		t.Fatalf("sensitive-only topic: %v", err)
	}
}

func TestQuestionLongRecord(t *testing.T) {
	value := strings.Repeat("example", 1800)
	text := "token=" + value + "\n" + strings.Repeat("长", 1100) + "releaseJob() 确认\n" + strings.Repeat("核对\n", 500)
	r, s := openStatic(t, "document", document(t, "计划.md", text))
	// A nested range may begin in the middle of a credential.
	s.spans = []span{{start: 1, end: 500}}
	got := askEvidence(t, r, []Scope{s}, "为什么releaseJob需要确认？")
	if len(got) != 4 || got[0].New != 2 || !strings.HasPrefix(got[0].Item.Evidence, "L2 …") ||
		!strings.Contains(got[0].Item.Evidence, "releaseJob()") {
		t.Fatalf("missed hit near end of long record: %+v", got[0])
	}
	for _, entry := range got {
		if strings.Contains(entry.Item.Evidence, "example") {
			t.Fatal("credential continuation disclosed")
		}
	}
}

func TestQuestionMetadataOnly(t *testing.T) {
	r, s := openStatic(t, "patch", review.StaticFile{Path: "after.go", OldPath: "before.go", Status: "R"})
	got, err := QuestionEvidence(t.Context(), r, "all", []Scope{s}, "after.go")
	if err != nil || len(got) != 1 || got[0].Old != 0 || got[0].New != 0 ||
		!strings.Contains(got[0].Item.Label, "before.go → after.go") || got[0].Item.Evidence != "Metadata only." {
		t.Fatalf("rename-only source: %+v %v", got, err)
	}
}

func TestQuestionStaleAndCancelled(t *testing.T) {
	r, s := openStatic(t, "document", document(t, "short.md", "one line"))
	s.spans = []span{{start: 0, end: 2}}
	if got, err := QuestionEvidence(t.Context(), r, "all", []Scope{s}, "one"); !errors.Is(err, review.ErrStale) || len(got) != 0 {
		t.Fatalf("returned stale excerpt: %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := QuestionEvidence(ctx, r, "all", []Scope{s}, "one"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan: %v", err)
	}
}
