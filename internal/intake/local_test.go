package intake

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/unified"
)

func localFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLocalSelection(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for name, data := range map[string]string{
		"文本.md": "\ufeff正文\r\n", "code/main.go": "package main",
		"code/paper.PDF": "%PDF-\xff", "doc.docx": "PK\x00\xff", "empty": "",
		".git/config": "", "code/node_modules/pkg/lib.js": "", "logo.png": "",
		"code/.env.test": "demo", "vendor/dependency.go": "",
	} {
		localFixture(t, dir, name, data)
	}
	got, err := Load(t.Context(), ".")
	want := Input{Name: filepath.Base(dir), Folder: true, Skipped: 5, Files: []Entry{
		{Path: "code/main.go", Data: []byte("package main")},
		{Path: "code/paper.PDF", Data: []byte("%PDF-\xff")},
		{Path: "doc.docx", Data: []byte("PK\x00\xff")},
		{Path: "empty", Data: []byte{}},
		{Path: "文本.md", Data: []byte("\ufeff正文\r\n")},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("folder = %+v, %v", got, err)
	}
	got, err = Load(t.Context(), filepath.Join("code", ".env.test"))
	want = Input{Name: ".env.test", Files: []Entry{{Path: ".env.test", Data: []byte("demo")}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("explicit file = %+v, %v", got, err)
	}
}

func checkLocalFailure(t *testing.T, ctx context.Context, path string, want error) {
	t.Helper()
	got, err := Load(ctx, path)
	if !errors.Is(err, want) || !reflect.DeepEqual(got, Input{}) {
		t.Fatalf("expected no partial data and %v, got %d files and %v", want, len(got.Files), err)
	}
}

func TestLocalFailure(t *testing.T) {
	dir := t.TempDir()
	got, err := Load(t.Context(), dir)
	if err != nil || !got.Folder || len(got.Files) != 0 {
		t.Fatalf("empty dir = %+v, %v", got, err)
	}
	checkLocalFailure(t, t.Context(), "", ErrPath)
	checkLocalFailure(t, t.Context(), filepath.Join(dir, "missing"), os.ErrNotExist)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	checkLocalFailure(t, ctx, dir, context.Canceled)
	localFixture(t, dir, "good.txt", "ok")
	localFixture(t, dir, "bad\u202ename", "hidden")
	checkLocalFailure(t, t.Context(), dir, ErrPath)
}

func TestPrivateSelectionRoot(t *testing.T) {
	dir := t.TempDir()
	doc := localFixture(t, dir, ".docker/config.json", "{}")
	for _, name := range []string{filepath.Dir(doc), doc} {
		checkLocalFailure(t, t.Context(), name, ErrPrivate)
	}
	regular := Input{Name: "other", Folder: true}
	for _, name := range []string{".docker", ".kube", ".ssh", ".aws", "secrets"} {
		secret := Input{Name: name, Folder: true, Files: []Entry{{"config.json", []byte("{}")}}}
		for _, inputs := range [][]Input{{secret}, {secret, regular}, {regular, secret}} {
			if repo, err := Open(t.Context(), inputs...); !errors.Is(err, ErrPrivate) || repo != nil {
				t.Errorf("private folder %s accepted: %v", name, err)
			}
		}
	}
}

func TestCompareSkipsUnseenCounterparts(t *testing.T) {
	a := Input{Name: "base", Folder: true, Skipped: 2, omitted: map[string]bool{"file": true, "linked": true}}
	b := Input{Name: "next", Folder: true, Files: []Entry{{"file", nil}, {"linked/sub/doc", nil}, {"linked-other/doc", nil}}}
	for _, inputs := range [][]Input{{a, b}, {b, a}} {
		_, s := openInputs(t, inputs...)
		if len(s.Files) != 1 || s.Files[0].Path != "linked-other/doc" || s.Skipped != 2 {
			t.Fatalf("false difference for unreadable path: %+v", s)
		}
	}
}

func TestLocalRejectLinks(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	document := localFixture(t, other, "outside.md", "not selected")
	localFixture(t, other, "sub/nested.md", "not selected")
	localFixture(t, dir, "inside.md", "selected")
	link := filepath.Join(dir, "alias")
	paths := []string{link, filepath.Join(link, "outside.md"), filepath.Join(link, "sub", "nested.md")}
	skipped := 1
	if err := os.Symlink(other, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		// Non-admin Windows users can usually create directory junctions
		// without the privilege needed for symlinks.
		shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		cmd := exec.CommandContext(t.Context(), shell, "-NoProfile", "-NonInteractive", "-Command",
			"New-Item -ItemType Junction -Path $env:TEST_LINK -Target $env:TEST_TARGET -ErrorAction Stop")
		cmd.Env = append(os.Environ(), "TEST_LINK="+link, "TEST_TARGET="+other)
		if err := cmd.Run(); err != nil {
			t.Skipf("junction creation unavailable: %v", err)
		}
	} else {
		fileLink := filepath.Join(dir, "link.md")
		if err := os.Symlink(document, fileLink); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, fileLink)
		skipped++
	}
	for _, path := range paths {
		checkLocalFailure(t, t.Context(), path, ErrPath)
	}
	got, err := Load(t.Context(), dir)
	if err != nil || got.Skipped != skipped || len(got.Files) != 1 || got.Files[0].Path != "inside.md" {
		t.Fatalf("folder with links = %+v, %v", got, err)
	}
	if !got.hides("alias/outside.md") || got.hides("inside.md") {
		t.Fatal("skipped directory not preserved for comparison")
	}
}

func TestLocalLimits(t *testing.T) {
	dir := t.TempDir()
	file := localFixture(t, dir, "test.txt", "x")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, scan := range []localScan{
		{visited: maxLocalEntries},
		{size: unified.MaxBytes},
		{input: Input{Files: make([]Entry, unified.MaxFiles)}},
	} {
		if err := scan.entry(t.Context(), root, "test.txt", "test.txt", 1); !errors.Is(err, unified.ErrTooLarge) {
			t.Errorf("expected limit error, got %v", err)
		}
	}
	if err := os.Truncate(file, unified.MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	checkLocalFailure(t, t.Context(), dir, unified.ErrTooLarge)
	checkLocalFailure(t, t.Context(), file, unified.ErrTooLarge)
	deep := t.TempDir()
	if err := os.MkdirAll(filepath.Join(deep, strings.Repeat("x/", maxLocalDepth+1)), 0700); err != nil {
		t.Fatal(err)
	}
	checkLocalFailure(t, t.Context(), deep, unified.ErrTooLarge)
}

func TestLocalChangeDuringRead(t *testing.T) {
	dir := t.TempDir()
	localFixture(t, dir, "file", "initial")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	before, err := root.Lstat("file")
	if err != nil {
		t.Fatal(err)
	}
	localFixture(t, dir, "file", "a different size")
	var scan localScan
	if err := scan.file(root, "file", "file", before); !errors.Is(err, errLocalChanged) || len(scan.input.Files) != 0 {
		t.Errorf("changed file = %v", err)
	}
	if err := scan.entry(t.Context(), root, "gone", "gone", 1); !errors.Is(err, os.ErrNotExist) || scan.input.Skipped != 0 {
		t.Errorf("missing file must fail, got %v", err)
	}
}
