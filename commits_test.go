package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/review"
)

type commitSnapshot struct {
	review.Snapshot
	commitNotice
	tag string
}

func (c testClient) changes(t *testing.T, mode string) commitSnapshot {
	t.Helper()
	w := c.send(t, c.request(t, "GET", "/api/files?mode="+mode, ""), 200)
	var s commitSnapshot
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	s.tag = w.Header().Get("ETag")
	return s
}

func commitFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	runGit(t, dir, append([]string{"-c", "user.name=Diffrail", "-c", "user.email=test@example.invalid", "commit", "-qm", "step"}, args...)...)
}

func TestCommitsFollowHead(t *testing.T) {
	repo := testRepo(t)
	c := client(repo, true)
	before := c.changes(t, "all")
	if before.Head == "" || len(before.Committed) != 0 {
		t.Fatal("unexpected initial notice")
	}
	// Only the staged version is committed. The same file is still dirty.
	commitFixture(t, repo.Dir)
	next := c.changes(t, "all")
	if next.Previous != before.Head || next.Head == before.Head || !slices.Equal(next.Committed, []string{testFile}) ||
		len(next.Files) != 1 || next.Files[0].Path != testFile {
		t.Fatalf("unexpected HEAD transition: %+v", next)
	}
	q := fileRequest{Path: testFile, Revision: next.Files[0].Revision, Mode: "all", Context: 3}
	if p := c.post(t, "patch", q, 200); !strings.Contains(p, "\n-staged\n+working\n") {
		t.Fatal("diff did not follow the new HEAD")
	}
	// Forced refreshes must not churn the ETag or invalidate an AI summary.
	again := c.changes(t, "all&force=1")
	if again.tag != next.tag || !slices.Equal(again.Committed, next.Committed) {
		t.Fatal("refresh changed the snapshot")
	}
	if staged := c.changes(t, "staged"); len(staged.Committed) != 0 {
		t.Fatal("another comparison inherited the notice")
	}

	// Move only the branch ref in this disposable repository, preserving
	// the dirty working file. A rewind is not a new commit.
	runGit(t, repo.Dir, "update-ref", "HEAD", before.Head, next.Head)
	if rewind := c.changes(t, "all"); rewind.Head != before.Head || len(rewind.Committed) != 0 {
		t.Fatal("rewind produced a notice")
	}
}

func TestCommitsIgnoreUnrelatedAndCheckout(t *testing.T) {
	repo := testRepo(t)
	c := client(repo, false)
	before := c.changes(t, "all")
	if err := os.WriteFile(filepath.Join(repo.Dir, "unchanged.txt"), []byte("other\n"), 0644); err != nil {
		t.Fatal(err)
	}
	commitFixture(t, repo.Dir, "--only", "--", "unchanged.txt")
	if s := c.changes(t, "all"); s.Head == before.Head || len(s.Committed) != 0 {
		t.Fatal("unrelated commit produced a notice")
	}
	runGit(t, repo.Dir, "checkout", "-qb", "another-branch")
	commitFixture(t, repo.Dir)
	if s := c.changes(t, "all"); s.Branch == before.Branch || len(s.Committed) != 0 {
		t.Fatal("branch switch produced a notice")
	}
	runGit(t, repo.Dir, "checkout", "-q", "--detach")
	c.changes(t, "all")
	runGit(t, repo.Dir, "--literal-pathspecs", "add", testFile)
	commitFixture(t, repo.Dir)
	if s := c.changes(t, "all"); s.Branch != "(detached)" || len(s.Committed) != 0 {
		t.Fatal("detached HEAD produced a notice")
	}
}

func TestCommitsInitialAndRename(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "--template=")
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("content\n"), 0644); err != nil {
		t.Fatal(err)
	}
	repo, err := openRepo(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	c := client(repo, true)
	c.changes(t, "all")
	runGit(t, dir, "add", "-f", "old.txt")
	commitFixture(t, dir)
	first := c.changes(t, "all")
	if first.Previous != "" || !slices.Equal(first.Committed, []string{"old.txt"}) {
		t.Fatalf("unexpected first commit: %+v", first)
	}
	runGit(t, dir, "mv", "old.txt", "new.txt")
	c.changes(t, "all")
	commitFixture(t, dir)
	if s := c.changes(t, "all"); s.Previous != first.Head || !slices.Equal(s.Committed, []string{"new.txt", "old.txt"}) {
		t.Fatalf("missing rename endpoints: %+v", s)
	}
}
