package review

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func (tr tree) objectID(rev string) string {
	tr.t.Helper()
	out, err := tr.run("rev-parse", "--verify", rev)
	if err != nil {
		tr.t.Fatalf("rev-parse %s: %v, %s", rev, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (tr tree) checkCommitted(before, after string, paths []string, want ...string) {
	tr.t.Helper()
	got, err := tr.Committed(tr.t.Context(), before, after, paths)
	if err != nil || !slices.Equal(got, want) {
		tr.t.Fatalf("%s..%s: got %q, %v, want %q", before, after, got, err, want)
	}
}

func TestCommittedPaths(t *testing.T) {
	tr := newTree(t)
	const destination = "目录/变动 [x].go"
	for _, path := range []string{"old", "again", "undo", "deleted", "-option", "glob1"} {
		tr.write(path, path+"\n")
	}
	tr.commit()
	before := tr.objectID("HEAD")
	tr.write("again", "committed\n")
	tr.write("undo", "not committed\n")
	tr.write("目录/placeholder", "not previously listed\n")
	tr.git("mv", "--", "old", destination)
	tr.git("rm", "-q", "--", "deleted")
	tr.write("-option", "new\n")
	tr.write("glob1", "replacement\n")
	paths := []string{"again", "undo", destination, "old", "deleted", "-option", "again", "glob[1]", "pending"}
	tr.checkCommitted(before, before, paths)
	tr.write("undo", "undo\n")
	tr.commit()
	after := tr.objectID("HEAD")
	// Further working-tree and index edits must not affect the commit delta.
	tr.write("again", "still being edited\n")
	tr.write("pending", "later\n")
	tr.git("add", "pending")
	tr.checkCommitted(before, after, paths, "again", destination, "old", "deleted", "-option")
	tr.checkCommitted(after, before, paths)
	tr.checkCommitted(before, after, nil)
}

func TestCommittedHistory(t *testing.T) {
	tr := newTree(t)
	tr.write("a", "original\n")
	tr.commit()
	first := tr.objectID("HEAD")
	paths := []string{"absent", "a"}
	tr.checkCommitted("", first, paths, "a")
	tr.write("a", "temporary\n")
	tr.commit()
	second := tr.objectID("HEAD")
	tr.write("a", "original\n")
	tr.commit()
	third := tr.objectID("HEAD")
	tr.checkCommitted(first, third, paths)
	tr.checkCommitted(second, third, paths, "a")
	tr.write("a", "amended\n")
	tr.git("add", "a")
	tr.git("commit", "--amend", "-qm", "amend")
	tr.checkCommitted(third, tr.objectID("HEAD"), paths)
	tr.git("checkout", "-qb", "side", first)
	tr.write("a", "side\n")
	tr.commit()
	tr.checkCommitted(second, tr.objectID("HEAD"), paths)
}

func TestCommittedValidation(t *testing.T) {
	tr := newTree(t)
	tr.write("a", "one\n")
	tr.commit()
	head := tr.objectID("HEAD")
	for _, tc := range []struct{ before, after, path string }{
		{"", "", "a"},
		{"", "HEAD", "a"},
		{"", "--output=unsafe", "a"},
		{head[:12], head, "a"},
		{head, head + "^", "a"},
		{strings.Repeat("z", len(head)), head, "a"},
		{"", strings.Repeat("0", len(head)), "a"},
		{"", tr.objectID("HEAD^{tree}"), "a"},
		{"", head, ".git/config"},
		{"", head, "../a"},
		{"", head, "x\x00b"},
	} {
		got, err := tr.Committed(t.Context(), tc.before, tc.after, []string{tc.path})
		if err == nil || len(got) != 0 {
			t.Fatalf("accepted %+v: %v", tc, got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tr.Committed(ctx, "", head, []string{"a"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled query: %v", err)
	}
}

func TestCommittedSHA256(t *testing.T) {
	tr := tree{&Repo{Dir: t.TempDir()}, t}
	if out, err := tr.run("init", "-q", "--template=", "--object-format=sha256", "-b", "main"); err != nil {
		t.Skipf("Git lacks SHA-256 support: %v, %s", err, out)
	}
	tr.write("a", "one\n")
	tr.commit()
	head := tr.objectID("HEAD")
	tr.checkCommitted("", head, []string{"a"}, "a")
	if _, err := tr.Committed(t.Context(), "", head[:40], []string{"a"}); err == nil {
		t.Fatal("accepted a shortened SHA-256 ID")
	}
}
