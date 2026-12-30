package unified

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/review"
)

func parse(t *testing.T, text string) []File {
	t.Helper()
	files, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestGitOutput(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		flags := []string{"-c", "user.name=Diffrail", "-c", "user.email=test@example.invalid", "-c", "core.autocrlf=false"}
		cmd := exec.CommandContext(t.Context(), "git", append(flags, args...)...)
		cmd.Dir = dir
		cmd.Env = slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(strings.ToUpper(s), "GIT_") })
		cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return string(out)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "--template=")
	write("old name.txt", "renamed\n")
	write("remove", "bye\n")
	write("script.sh", "run\n")
	write("edit.txt", "one\nold\r\nend")
	git("add", "-A")
	git("commit", "-qm", "base")
	git("mv", "old name.txt", "新 文件.txt")
	git("rm", "-q", "remove")
	write("edit.txt", "one\nnew\nend\n")
	write("empty", "")
	write("image data", "abc\x00binary")
	write("新增.txt", "first\nlast")
	git("add", "-A")
	git("update-index", "--chmod=+x", "script.sh")
	check := func(body string) {
		t.Helper()
		files := parse(t, body)
		want := map[string]string{"新 文件.txt": "R", "remove": "D", "script.sh": "M", "edit.txt": "M", "empty": "A", "image data": "A", "新增.txt": "A"}
		var patches strings.Builder
		for _, f := range files {
			if f.Status != want[f.Path] {
				t.Fatalf("%s: got %s, want %s", f.Path, f.Status, want[f.Path])
			}
			delete(want, f.Path)
			if f.Binary != (f.Path == "image data") {
				t.Fatalf("binary status: %s", f.Path)
			}
			switch f.Path {
			case "新 文件.txt":
				if f.OldPath != "old name.txt" {
					t.Fatalf("rename from %q", f.OldPath)
				}
			case "新增.txt":
				if f.Added != 2 || f.Deleted != 0 || !f.Changes[1].NoNewline {
					t.Fatal("incorrect new lines")
				}
			case "remove":
				if f.Added != 0 || f.Deleted != 1 || f.Changes[0].Old != 1 {
					t.Fatal("incorrect deletion")
				}
			case "edit.txt":
				if f.Added != 2 || f.Deleted != 2 || !f.Changes[0].CRLF || !f.Changes[1].NoNewline {
					t.Fatal("incorrect edit")
				}
			default:
				if len(f.Changes) != 0 {
					t.Fatalf("unexpected lines: %s", f.Path)
				}
			}
			patches.WriteString(f.Patch)
		}
		if len(want) > 0 || !strings.Contains(body, patches.String()) {
			t.Fatalf("missing or fragmented patches: %v", want)
		}
	}
	check(git("diff", "--cached", "-M"))
	check(git("diff", "--cached", "-M", "--abbrev=1"))
	check(git("diff", "--cached", "-M", "--full-index"))
	check(git("-c", "core.quotePath=false", "diff", "--cached", "-M", "--binary"))
	git("commit", "-qm", "review fixture")
	mail := git("format-patch", "-1", "--stdout")
	check(mail)
	if files, err := Parse([]byte(mail + mail)); !errors.Is(err, ErrMultipleCommits) || files != nil {
		t.Fatalf("multiple messages: %v", err)
	}
}

func TestHunksAndLineNumbers(t *testing.T) {
	body := "--- a/x\t2026-01-01\n+++ b/x\t2026-01-02\n" +
		"@@ -5,3 +5,4 @@ func hello()\n context\n--first\n+-first\n+extra\n after\n" +
		"@@ -20 +21 @@\n-old\r\n\\ No newline at end of file\n+new\r\n"
	f := parse(t, body)[0]
	want := []review.Change{
		{Old: 6, Text: "-first", Hunk: true, Header: "func hello()"},
		{New: 6, Text: "-first"}, {New: 7, Text: "extra"},
		{Old: 20, Text: "old\r", Hunk: true, NoNewline: true},
		{New: 21, Text: "new", CRLF: true},
	}
	if f.Path != "x" || f.Added != 3 || f.Deleted != 2 || !slices.Equal(f.Changes, want) {
		t.Fatalf("got %+v", f)
	}
	transport := parse(t, "\ufeff"+strings.ReplaceAll(body, "\n", "\r\n"))[0]
	if !slices.Equal(transport.Changes, want) {
		t.Fatalf("CRLF transport: %v", transport.Changes)
	}
}

func TestHeadersInsideHunks(t *testing.T) {
	a := "--- before.txt\n+++ after.txt\n@@ -1 +1 @@\n--- removed\n+++ added\n"
	b := "--- /dev/null\n+++ b/dir/with spaces\n@@ -0,0 +1 @@\n+next"
	files := parse(t, a+b)
	if len(files) != 2 || files[0].Patch != a || files[0].OldPath != "before.txt" ||
		files[0].Path != "after.txt" || files[0].Changes[1].Text != "++ added" ||
		files[1].Patch != b || files[1].Path != "dir/with spaces" || files[1].Status != "A" {
		t.Fatalf("%+v", files)
	}
}

func TestChangeBlocksWithinHunks(t *testing.T) {
	body := "--- a/x\n+++ b/x\n@@ -1,4 +1,4 @@ fn\n-old\n+new\n \n-x\n+y\n end\n" +
		"@@ -5 +5 @@\n-first\n+last\n"
	f := parse(t, body)[0]
	want := []review.Change{
		{Old: 1, Text: "old", Hunk: true, Header: "fn"}, {New: 1, Text: "new"},
		{Old: 3, Text: "x", Hunk: true}, {New: 3, Text: "y"},
		{Old: 5, Text: "first", Hunk: true}, {New: 5, Text: "last"},
	}
	if !slices.Equal(f.Changes, want) {
		t.Fatalf("lost block boundary: %+v", f.Changes)
	}
}

func TestQuotedAndAmbiguousPaths(t *testing.T) {
	quoted := `diff --git "a/\351\233\252 \"name\"" "b/\351\233\252 \"name\""
old mode 100644
new mode 100755
`
	spaces := "diff --git a/dir b/sub b/dir b/sub\nnew file mode 100644\n"
	copyFile := "diff --git a/dir b/one b/other\nsimilarity index 100%\ncopy from dir b/one\ncopy to other\n"
	files := parse(t, quoted+spaces+copyFile)
	if len(files) != 3 || files[0].Path != `雪 "name"` || files[1].Path != "dir b/sub" ||
		files[2].Status != "C" || files[2].OldPath != "dir b/one" {
		t.Fatalf("%+v", files)
	}
}

func TestMetadataOnlySections(t *testing.T) {
	const (
		move     = "diff --git a/a.txt b/b.txt\n"
		rename   = "rename from a.txt\nrename to b.txt\n"
		copyFile = "copy from a.txt\ncopy to b.txt\n"
		modify   = "diff --git a/x b/x\nold mode 100644\nnew mode 100755\n"
		add      = "diff --git a/x b/x\nnew file mode 100644\n"
		remove   = "diff --git a/x b/x\ndeleted file mode 100644\n"
		changed  = "index 1111111..2222222 100644\n"
		same     = "index abcdef0..abcdef0 100644\n"
		similar  = "similarity index 95%\n"
		equal    = "similarity index 100%\n"
	)
	for name, truncated := range map[string]string{
		"rename with edit":              move + similar + rename + changed,
		"rename missing body and index": move + similar + rename,
		"copy with edit":                move + similar + copyFile,
		"rename contradictory index":    move + equal + rename + changed,
		"copy without score":            move + copyFile + changed,
		"mode with edit":                modify + changed,
		"rewrite without body":          modify + "dissimilarity index 100%\n",
		"nonempty creation":             add + "index 0000000..1234567\n",
		"nonempty deletion":             remove + "index 1234567..0000000\n",
		"invalid empty side":            add + "index 1234567..e69de29\n",
		"empty prefix only":             add + "index 0000000..e69de29bbff\n",
		"ambiguous one digit":           add + "index 0..e\n",
	} {
		// A valid file before or after the truncated one must not be returned.
		first := "diff --git a/y b/y\nnew file mode 100644\n"
		for _, body := range []string{truncated, first + truncated, truncated + first} {
			if files, err := Parse([]byte(body)); !errors.Is(err, ErrInvalid) || files != nil {
				t.Errorf("%s accepted: %d files, %v", name, len(files), err)
				break
			}
		}
	}
	for _, body := range []string{
		move + rename, move + equal + rename + same, move + equal + copyFile, modify, modify + same,
		add, remove, add + "index 0000000..e69de29\n", remove + "index 473a0f4..0000000\n",
		move + similar + rename + changed + "--- a/a.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-old\n+new\n",
		move + similar + copyFile + changed + "Binary files a/a.txt and b/b.txt differ\n",
		modify + changed + "--- a/x\n+++ b/x\n@@ -1 +1 @@\n-old\n+new\n",
		add + "index 0000000..1234567\nBinary files /dev/null and b/x differ\n",
	} {
		if files, err := Parse([]byte(body)); err != nil || len(files) != 1 {
			t.Errorf("valid file rejected: %q: %v", body, err)
		}
	}
}

func TestLongLine(t *testing.T) {
	raw := strings.Repeat("界a", 3200)
	body := "--- /dev/null\n+++ b/long\n@@ -0,0 +1 @@ fn\n+" + raw + "\n\\ No newline at end of file\n"
	f := parse(t, body)[0]
	var s strings.Builder
	for i, c := range f.Changes {
		if c.New != 1 || c.Continued != (i > 0) || c.Hunk != (i == 0) || c.NoNewline != (i == len(f.Changes)-1) ||
			!utf8.ValidString(c.Text) || len(c.Text) > 4096 {
			t.Fatalf("broken fragment %d", i)
		}
		s.WriteString(c.Text)
	}
	if f.Added != 1 || raw != s.String() {
		t.Fatal("lost or double counted a long line")
	}
}

func TestRejected(t *testing.T) {
	const header = "--- a/x\n+++ b/x\n"
	const valid = header + "@@ -1 +1 @@\n-a\n+b\n"
	for name, bad := range map[string]string{
		"empty": "", "not a patch": "plain text\n", "html": "<html>error</html>\n", "invalid encoding": valid + "\xff",
		"nul": valid + "\x00", "missing header": header, "missing hunk": header + "-before\n+after\n",
		"truncated": header + "@@ -1 +1,2 @@\n-old\n+new\n", "bad range": header + "@@ -0 +1 @@\n-a\n+b\n",
		"overlap": valid + "@@ -1 +1 @@\n-a\n+b\n", "overflow": header + "@@ -12345678901234567890123 +1 @@\n-a\n+b\n",
		"wrong count": header + "@@ -1 +1 @@\n-a\n-b\n+c\n", "trailing": valid + "+extra\n",
		"invalid suffix":       header + "@@ -1 +1 @@bad\n-a\n+b\n",
		"duplicate index":      "diff --git a/x b/x\nindex 1..2\nindex 1..2\n" + valid,
		"invalid marker":       "diff --git a/x b/x\nBinary files ../x and b/x differ\n",
		"eof followed by data": header + "@@ -1,2 +1 @@\n-a\n\\ No newline at end of file\n-b\n+c\n",
		"traversal in header":  "diff --git a/x\t../../file b/x\t../../file\nnew file mode 100644\n",
		"extra signature":      "From " + strings.Repeat("0", 40) + " Mon Sep 17 00:00:00 2001\n\ndiff --git a/x b/x\n" + valid + "-- \nsignature\ntrailer\n",
		"repeated path":        valid + valid, "mixed": valid + "From xyz\n", "orphan marker": header + "\\ No newline at end of file\n",
		"combined": "diff --cc x\nindex 1,2..3\n", "bad metadata": "diff --git a/x b/x\nold mode 100644\n",
		"different paths": "diff --git a/y b/y\n" + valid, "unfinished binary": "diff --git a/x b/x\nGIT binary patch\nliteral 10\n",
		"malformed binary": "diff --git a/x b/x\nGIT binary patch\nliteral 1\nA?????\x01\n",
		"wrong rename":     "diff --git a/x b/y\nrename from z\nrename to y\n",
		"unsafe rename":    "diff --git a/x b/y\nrename from ../x\nrename to y\n",
		"no paths":         "--- /dev/null\n+++ /dev/null\n@@ -1 +1 @@\n-a\n+b\n",
	} {
		if f, err := Parse([]byte(bad)); !errors.Is(err, ErrInvalid) || f != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"../escape", "a/../../x", "C:/tmp/x", `..\x`, "/root/x", "//server/share", ".git/config", "git~1/HEAD", "b/name\u202Etxe",
		`"a/\056\056/x"`, `"a/name\000x"`, `"a/x\377"`, `"unclosed`} {
		body := "--- /dev/null\n+++ " + name + "\n@@ -0,0 +1 @@\n+unsafe\n"
		if f, err := Parse([]byte(body)); !errors.Is(err, ErrInvalid) || f != nil {
			t.Errorf("path %q: %v", name, err)
		}
	}
}

func TestLimits(t *testing.T) {
	var many strings.Builder
	for i := 0; i <= MaxFiles; i++ {
		fmt.Fprintf(&many, "diff --git a/f%d b/f%d\nnew file mode 100644\n", i, i)
	}
	for _, data := range [][]byte{make([]byte, MaxBytes+1), []byte(strings.Repeat("+\n", MaxLines+1)), []byte(many.String())} {
		if files, err := Parse(data); !errors.Is(err, ErrTooLarge) || files != nil {
			t.Fatalf("limit: %v", err)
		}
	}
}

func TestLargeDiff(t *testing.T) {
	const rows = 100_001
	body := fmt.Sprintf("--- /dev/null\n+++ ./large.txt\n@@ -0,0 +1,%d @@\n", rows) +
		strings.Repeat("+each changed line must remain individually reachable\n", rows-1) + "+final change\n"
	file := parse(t, body)[0]
	last := file.Changes[len(file.Changes)-1]
	if file.Path != "large.txt" || file.Added != rows || last.New != rows || last.Text != "final change" {
		t.Fatal("large diff lost its last line")
	}
}

func FuzzParse(f *testing.F) {
	f.Add("--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n")
	f.Add("diff --git a/x b/y\nsimilarity index 100%\nrename from x\nrename to y\n")
	f.Add("diff --git a/x b/x\nGIT binary patch\nliteral 0\nHcmV?d00001\n")
	f.Fuzz(func(t *testing.T, text string) {
		files, err := Parse([]byte(text))
		if err != nil {
			if files != nil {
				t.Fatal("partial results on error")
			}
			return
		}
		for _, file := range files {
			if file.Path == "" || file.Patch == "" || !strings.Contains(text, file.Patch) {
				t.Fatal("unexpected file section")
			}
			added, deleted := 0, 0
			for _, c := range file.Changes {
				if !utf8.ValidString(c.Text) || len(c.Text) > 4096 || (c.Old > 0) == (c.New > 0) {
					t.Fatal("invalid change record")
				}
				if !c.Continued {
					if c.New > 0 {
						added++
					} else {
						deleted++
					}
				}
			}
			if added != file.Added || deleted != file.Deleted {
				t.Fatal("inconsistent totals")
			}
		}
	})
}
