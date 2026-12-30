package review

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type tree struct {
	*Repo
	t *testing.T
}

func newTree(t *testing.T) tree {
	t.Helper()
	tr := tree{&Repo{Dir: t.TempDir()}, t}
	tr.git("init", "-q", "--template=", "-b", "main")
	tr.git("config", "core.autocrlf", "false")
	return tr
}

func (tr tree) run(args ...string) ([]byte, error) {
	flags := []string{"-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false"}
	cmd := exec.CommandContext(tr.t.Context(), "git", append(flags, args...)...)
	cmd.Dir = tr.Dir
	cmd.Env = append(gitEnv(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	return cmd.CombinedOutput()
}

func (tr tree) git(args ...string) {
	tr.t.Helper()
	if out, err := tr.run(args...); err != nil {
		tr.t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func (tr tree) write(path, data string) {
	tr.t.Helper()
	name := filepath.Join(tr.Dir, path)
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0644); err != nil {
		tr.t.Fatal(err)
	}
}

func (tr tree) commit() {
	tr.t.Helper()
	tr.git("add", "-A")
	tr.git("commit", "-qm", "fixture")
}

func (tr tree) scan(mode string) map[string]File {
	tr.t.Helper()
	s, err := tr.Scan(tr.t.Context(), mode)
	if err != nil {
		tr.t.Fatal(err)
	}
	result := make(map[string]File)
	for i, f := range s.Files {
		if f.Revision == "" || i > 0 && f.Path <= s.Files[i-1].Path {
			tr.t.Fatalf("expected sorted, distinct, versioned files: %+v", s.Files)
		}
		result[f.Path] = f
	}
	return result
}

func (tr tree) patch(mode string, f File, want ...string) string {
	tr.t.Helper()
	p, err := tr.Patch(tr.t.Context(), mode, f, 3)
	if err != nil {
		tr.t.Fatal(err)
	}
	for _, item := range want {
		if !strings.Contains(p, item) {
			tr.t.Fatalf("%s %q missing %q in %q", mode, f.Path, item, p)
		}
	}
	return p
}

func TestUnbornAndUntracked(t *testing.T) {
	tr := newTree(t)
	tr.write(".gitignore", "ignored\n")
	tr.write("ignored", "secret\n")
	tr.write("src/code", "stage\n")
	tr.git("add", "-A")
	tr.write("src/code", "working\n")
	tr.write("one 空 [x].txt", "first\nlast")
	tr.write("empty", "")
	tr.write("-", "dash\n")
	tr.write("image", "abc\x00xyz")
	repo, err := Open(t.Context(), filepath.Join(tr.Dir, "src"))
	if err != nil || !strings.EqualFold(repo.Dir, tr.Dir) {
		t.Fatalf("open: %+v %v", repo, err)
	}
	s, err := repo.Scan(t.Context(), "all")
	if err != nil || s.Head != "" || s.Branch != "main" || len(s.Files) != 6 {
		t.Fatalf("initial scan: %+v %v", s, err)
	}
	all, staged, work := tr.scan("all"), tr.scan("staged"), tr.scan("unstaged")
	if len(staged) != 2 || len(work) != 5 || !work["image"].Binary || work["empty"].Added != 0 {
		t.Fatalf("staged %+v, unstaged %+v", staged, work)
	}
	f := all["one 空 [x].txt"]
	if f.Status != "?" || f.Added != 2 || f.Deleted != 0 || f.Binary {
		t.Fatalf("new file: %+v", f)
	}
	tr.patch("all", f, "+first\n+last", "No newline")
	tr.patch("all", all["src/code"], "new file", "+working")
	tr.patch("staged", staged["src/code"], "+stage")
	tr.patch("unstaged", work["src/code"], "-stage\n+working")
	tr.patch("unstaged", work["-"], "+dash")
	tr.patch("all", all["image"], "Binary files")
	tr.patch("all", all["empty"], "new file mode")
}

func TestNetChangesAndLiteralPaths(t *testing.T) {
	tr := newTree(t)
	for _, name := range []string{"reverted", "touched", "removed", "old", "a[1]", "a1", "image"} {
		tr.write(name, name+"\n")
	}
	tr.commit()
	tr.git("mv", "--", "old", "-new 空")
	tr.git("rm", "--", "removed")
	tr.write("reverted", "stage\n")
	tr.git("add", "reverted")
	tr.write("reverted", "reverted\n")
	tr.write("a[1]", "literal\n")
	tr.write("a1", "glob\n")
	tr.write("image", "binary\x00")
	past := time.Unix(1234567890, 0)
	if err := os.Chtimes(filepath.Join(tr.Dir, "touched"), past, past); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(tr.Dir, ".git", "index")
	before, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	all, staged, work := tr.scan("all"), tr.scan("staged"), tr.scan("unstaged")
	if len(all) != 5 || all["-new 空"].OldPath != "old" || all["-new 空"].Status != "R" ||
		all["removed"].Status != "D" || all["removed"].Deleted != 1 || !all["image"].Binary {
		t.Fatalf("net changes: %+v", all)
	}
	tr.patch("all", all["-new 空"], "rename from old", "rename to -new 空")
	tr.patch("all", all["removed"], "-removed")
	tr.patch("staged", staged["reverted"], "-reverted\n+stage")
	tr.patch("unstaged", work["reverted"], "-stage\n+reverted")
	if strings.Contains(tr.patch("all", all["a[1]"], "+literal"), "glob") {
		t.Fatal("literal filename matched another file")
	}
	after, err := os.Stat(index)
	if err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("index was refreshed: %v", err)
	}
}

func TestDeletionAndRecreation(t *testing.T) {
	tr := newTree(t)
	tr.write("same", "hello\n")
	tr.write("changed", "hello\n")
	tr.write("moved", "original\n")
	tr.commit()
	tr.git("rm", "--cached", "same", "changed")
	tr.git("mv", "moved", "copy")
	tr.write("moved", "original\n")
	tr.write("changed", "world\n")
	all := tr.scan("all")
	if len(all) != 2 || all["copy"].Status != "A" || all["changed"].Status != "M" || tr.scan("staged")["same"].Status != "D" ||
		tr.scan("unstaged")["changed"].Status != "?" {
		t.Fatalf("recreated paths: %+v", all)
	}
	tr.patch("all", all["changed"], "-hello\n+world")
	tr.patch("all", all["copy"], "new file", "+original")
}

func TestFileDirectoryTransitions(t *testing.T) {
	tr := newTree(t)
	for name, text := range map[string]string{
		"pkg": "gone", "flat/child": "obsolete",
		"down": "descend", "up/main": "ascend", "up/extra": "remove sibling",
		"left": "move right", "right/source": "move left",
	} {
		tr.write(name, text+"\n")
	}
	tr.commit()
	tr.git("rm", "-qr", "--", "pkg", "flat", "down", "up", "left", "right")
	for name, text := range map[string]string{
		"pkg/sub.js": "child", "flat": "parent",
		"down/test.ts": "descend", "down/extra.ts": "add sibling", "up": "ascend",
		"right": "move right", "left/dest": "move left",
	} {
		tr.write(name, text+"\n")
	}
	tr.git("add", "-A")
	for _, mode := range []string{"all", "staged"} {
		files := tr.scan(mode)
		tr.checkChanges(mode, files["pkg"], Change{Old: 1, Text: "gone", Hunk: true})
		tr.checkChanges(mode, files["flat/child"], Change{Old: 1, Text: "obsolete", Hunk: true})
		for path, want := range map[string]string{
			"pkg": "-gone", "pkg/sub.js": "+child", "flat": "+parent", "flat/child": "-obsolete",
			"down/test.ts": "rename from down\nrename to down/test.ts", "down/extra.ts": "+add sibling",
			"up": "rename from up/main\nrename to up", "up/extra": "-remove sibling",
			"right": "rename from left\nrename to right", "left/dest": "rename from right/source\nrename to left/dest",
		} {
			p := tr.patch(mode, files[path], want)
			if strings.Count(p, "diff --git ") != 1 {
				t.Errorf("%s %s returned unrelated sections: %q", mode, path, p)
			}
		}
	}
	// A stale request can still match one addition with the same object ID,
	// but at a different path. Counting patch sections alone is insufficient.
	flat := tr.scan("staged")["flat"]
	if err := os.Remove(filepath.Join(tr.Dir, "flat")); err != nil {
		t.Fatal(err)
	}
	tr.write("flat/other", "parent\n")
	tr.git("add", "-A")
	if patch, err := tr.Patch(t.Context(), "staged", flat, 3); !errors.Is(err, ErrStale) || patch != "" {
		t.Fatalf("stale path matched a child: %q, %v", patch, err)
	}
	tr.rejectChanges("staged", flat, ErrStale)
}

func TestRevisionAndProbe(t *testing.T) {
	tr := newTree(t)
	tr.write("code", "base\n")
	tr.write("other", "other\n")
	tr.commit()
	tr.write("code", "stage\n")
	tr.git("add", "code")
	tr.write("code", "first\n")
	tr.write("other", "another\n")
	probe := func() string {
		s, err := tr.Probe(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	initial, staged := tr.scan("all"), tr.scan("staged")
	a := probe()
	if a == "" || probe() != a {
		t.Fatal("unstable probe on unchanged tree")
	}
	tr.write("code", "again\n")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(tr.Dir, "code"), past, past); err != nil {
		t.Fatal(err)
	}
	next := tr.scan("all")
	if a == probe() || initial["code"].Revision == next["code"].Revision ||
		initial["other"].Revision != next["other"].Revision ||
		staged["code"].Revision != tr.scan("staged")["code"].Revision {
		t.Fatal("probe or per-file revision did not track changes precisely")
	}
	tr.git("commit", "-qm", "unrelated", "--", "other")
	if tr.scan("all")["code"].Revision != next["code"].Revision {
		t.Fatal("unrelated commit cleared a review")
	}
	tr.git("commit", "-qm", "new baseline")
	if tr.scan("all")["code"].Revision == next["code"].Revision {
		t.Fatal("changed baseline did not clear review")
	}
}

func TestLimitsAndBoundaries(t *testing.T) {
	tr := newTree(t)
	for _, p := range []string{"", ".", "..", "/absolute", "../outside", "src/../a", ".GiT/config", "a\x00b"} {
		if _, err := tr.Patch(t.Context(), "all", File{Path: p, Status: "?"}, 3); err == nil {
			t.Fatalf("accepted unsafe path %q", p)
		}
	}
	if _, err := tr.Scan(t.Context(), "arbitrary"); err == nil {
		t.Fatal("invalid mode accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tr.Probe(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe: %v", err)
	}
	tr.write("large", "old\n")
	tr.commit()
	data := strings.Repeat("x", maxPatch+1)
	tr.write("large", data)
	tr.write("new", data)
	all := tr.scan("all")
	for _, path := range []string{"large", "new"} {
		if p, err := tr.Patch(t.Context(), "all", all[path], 3); p != "" || !errors.Is(err, ErrTooLarge) {
			t.Fatalf("oversize %s returned %d bytes and %v", path, len(p), err)
		}
	}
}

func TestRefreshAndDetachedHead(t *testing.T) {
	tr := newTree(t)
	first, probe, err := tr.Refresh(t.Context(), "all", "")
	if err != nil || probe == "" || first.Files == nil || len(first.Files) != 0 {
		t.Fatalf("first refresh: %+v, %q, %v", first, probe, err)
	}
	next, same, err := tr.Refresh(t.Context(), "all", probe)
	if err != nil || same != probe || next.Files != nil {
		t.Fatalf("unchanged: %+v, %q, %v", next, same, err)
	}
	tr.write("a", "one\n")
	tr.commit()
	tr.git("checkout", "-q", "--detach")
	tr.write("a", "two\n")
	next, changed, err := tr.Refresh(t.Context(), "all", probe)
	if err != nil || changed == probe || len(next.Files) != 1 || next.Head == "" || next.Branch != "(detached)" {
		t.Fatalf("changed: %+v, %q, %v", next, changed, err)
	}
}

func TestUntrackedPatchApplies(t *testing.T) {
	tr := newTree(t)
	tr.write("mixed line endings.txt", "one\r\n\r\nthree\nlast")
	tr.write("empty", "")
	tr.write("中文", "\n")
	if runtime.GOOS != "windows" {
		tr.write("tab\tand\nline", "two\nlines\n")
	}
	var patches strings.Builder
	for _, file := range tr.scan("all") {
		patches.WriteString(tr.patch("all", file))
	}
	if !strings.Contains(patches.String(), "+one\r\n+\r\n+three\n+last\n\\ No newline") {
		t.Fatalf("lost line endings: %q", patches.String())
	}
	input := filepath.Join(t.TempDir(), "changes.diff")
	if err := os.WriteFile(input, []byte(patches.String()), 0600); err != nil {
		t.Fatal(err)
	}
	tr.git("apply", "--check", "--reverse", input)
}

func TestDiffOptionsAndEnvironment(t *testing.T) {
	tr := newTree(t)
	tr.write(".gitattributes", "*.txt diff=custom\n")
	tr.write("code.txt", "before\nold\nafter\n")
	tr.commit()
	tr.git("config", "diff.noprefix", "true")
	tr.git("config", "diff.outputIndicatorNew", ">")
	tr.git("config", "diff.custom.textconv", "missing-diffrail-textconv")
	tr.git("config", "diff.external", "missing-diffrail-external")
	tr.write("code.txt", "before\nnew\nafter\n")
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(t.TempDir(), "other-index"))
	t.Setenv("GIT_DIFF_OPTS", "--unified=99")
	f := tr.scan("all")["code.txt"]
	tr.patch("all", f, "--- a/code.txt", "+++ b/code.txt", " before\n-old\n+new\n after")
	p, err := tr.Patch(t.Context(), "all", f, 0)
	if err != nil || !strings.Contains(p, "@@ -2 +2 @@") || strings.Contains(p, " after\n") {
		t.Fatalf("zero context: %q, %v", p, err)
	}
}

func TestConflictIsExplicit(t *testing.T) {
	tr := newTree(t)
	tr.write("code", "base\n")
	tr.commit()
	tr.git("checkout", "-qb", "side")
	tr.write("code", "side\n")
	tr.commit()
	tr.git("checkout", "-q", "main")
	tr.write("code", "main\n")
	tr.commit()
	if _, err := tr.run("merge", "--no-edit", "side"); err == nil {
		t.Fatal("expected a merge conflict")
	}
	for _, mode := range []string{"all", "staged", "unstaged"} {
		f := tr.scan(mode)["code"]
		if f.Status != "U" {
			t.Fatalf("%s conflict: %+v", mode, f)
		}
		if mode != "staged" {
			tr.patch(mode, f, "@@ -", "+<<<<<<<", "+>>>>>>>")
		}
	}
}

func TestNoUntrackedSymlinkTraversal(t *testing.T) {
	tr := newTree(t)
	target := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(target, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{"dir/private", "alias/config"}
	if err := os.Symlink(target, filepath.Join(tr.Dir, "link")); err == nil {
		paths = append(paths, "link")
		if err := os.Symlink(".git", filepath.Join(tr.Dir, "alias")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(target), filepath.Join(tr.Dir, "dir")); err != nil {
			t.Fatal(err)
		}
	} else if runtime.GOOS == "windows" {
		// A directory junction needs no symlink privilege.
		cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"$ErrorActionPreference = 'Stop'; New-Item -ItemType Junction -Path dir -Target $env:TARGET_DIR; New-Item -ItemType Junction -Path alias -Target (Resolve-Path -LiteralPath .git).Path")
		cmd.Dir = tr.Dir
		cmd.Env = append(gitEnv(), "TARGET_DIR="+filepath.Dir(target))
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("junctions unavailable: %v, %s", err, output)
		}
	} else {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, path := range paths {
		p, err := tr.Patch(t.Context(), "all", File{Path: path, Status: "?"}, 3)
		if err == nil || p != "" {
			t.Fatalf("accepted symlink %q", path)
		}
		// Even matching metadata cannot authorize a link to .git or a
		// directory outside the root.
		info, err := os.Lstat(filepath.Join(tr.Dir, path))
		if err != nil {
			t.Fatal(err)
		}
		f := File{Path: path, Status: "?", scanMode: "all", worktree: info}
		want := ErrStale
		if path == "link" {
			want = ErrNotText
		}
		tr.rejectChanges("all", f, want)
	}
}

func TestDirtySubmodule(t *testing.T) {
	tr := newTree(t)
	tr.git("init", "-q", "--template=", "child")
	tr.write("child/code", "original\n")
	tr.git("-C", "child", "add", "code")
	tr.git("-C", "child", "commit", "-qm", "submodule")
	tr.commit()
	tr.write("child/code", "changed\n")
	files := tr.scan("all")
	if len(files) != 1 || files["child"].Status != "M" {
		t.Fatalf("dirty submodule: %+v", files)
	}
	tr.patch("all", files["child"], "Subproject commit", "-dirty")
	if files["child"].CanSummarize() {
		t.Fatal("submodule advertised as text")
	}
	tr.rejectChanges("all", files["child"], ErrNotText)
}
