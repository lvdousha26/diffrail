package edit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0750); err != nil {
		t.Fatal(err)
	}
}

func checkDisk(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Errorf("unexpected disk contents (%d bytes, want %d)", len(data), len(want))
	}
}

func TestRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name, initial, shown, input, saved, eol string
	}{
		{"empty", "", "", "first", "first", "LF"},
		{"no final newline", "abc", "abc", "def", "def", "LF"},
		{"LF", "a\nb\n", "a\nb\n", "c\nd\n", "c\nd\n", "LF"},
		{"CRLF", "a\r\nb", "a\nb", "a\nc\n", "a\r\nc\r\n", "CRLF"},
		{"BOM", bom + "a\r\n", "a\n", "雪\n\n", bom + "雪\r\n\r\n", "CRLF"},
		{"remove final newline", "a\n", "a\n", "a", "a", "LF"},
		{"empty BOM", bom, "", "b", bom + "b", "LF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			const path = "src/中文/-文件 [v1].md"
			full := filepath.Join(dir, path)
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			write(t, full, tc.initial)
			info, err := os.Stat(full)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := Read(dir, path)
			if err != nil || doc.Text != tc.shown || doc.EOL != tc.eol || doc.Version == "" {
				t.Fatalf("read = %+v, %v", doc, err)
			}
			unchanged, err := Save(dir, path, doc.Version, doc.Text)
			if err != nil || unchanged != doc {
				t.Fatalf("no-op = %+v, %v", unchanged, err)
			}
			checkDisk(t, full, tc.initial)
			saved, err := Save(dir, path, doc.Version, tc.input)
			if err != nil || saved.Text != tc.input || saved.Version == doc.Version {
				t.Fatalf("save = %+v, %v", saved, err)
			}
			checkDisk(t, full, tc.saved)
			reloaded, err := Read(dir, path)
			if err != nil || reloaded != saved {
				t.Fatalf("reload = %+v, %v, want %+v", reloaded, err, saved)
			}
			updated, err := os.Stat(full)
			if err != nil || updated.Mode() != info.Mode() {
				t.Fatalf("permissions changed: %v, %v", updated, err)
			}
		})
	}
}

func TestConflict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	write(t, path, "first\n")
	doc, err := Read(dir, "file")
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"", "invalid", strings.Repeat("0", 64)} {
		if _, err := Save(dir, "file", version, "new"); !errors.Is(err, ErrConflict) {
			t.Errorf("invalid version %q: %v", version, err)
		}
		checkDisk(t, path, "first\n")
	}
	for _, change := range []string{"other\n", "first\r\n", bom + "first\n", "a\x00", strings.Repeat("x", maxBytes+1)} {
		write(t, path, change)
		if _, err := Save(dir, "file", doc.Version, "new"); !errors.Is(err, ErrConflict) {
			t.Errorf("external change: %v", err)
		}
		checkDisk(t, path, change)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(dir, "file", doc.Version, "new"); !errors.Is(err, ErrConflict) {
		t.Errorf("deleted: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("recreated deleted file: %v", err)
	}
}

func TestConcurrentSaves(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	write(t, path, "old")
	doc, err := Read(dir, "file")
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for _, value := range []string{"first", "second"} {
		go func() {
			_, err := Save(dir, "file", doc.Version, value)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, ErrConflict) || b == nil && errors.Is(a, ErrConflict)) {
		t.Fatalf("want exactly one successful save: %v, %v", a, b)
	}
}

func TestRejectInvalidText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	for _, data := range []string{"bad\xff", "a\x00b", "a\rb", "a\nb\r\n", strings.Repeat("x", maxBytes+1)} {
		write(t, path, data)
		if _, err := Read(dir, "file"); err == nil {
			t.Error("read invalid text")
		}
		if _, err := Save(dir, "file", version(data), "replacement"); err == nil {
			t.Error("overwrote invalid file")
		}
		write(t, path, "a\r\n")
		if _, err := Save(dir, "file", version("a\r\n"), data); err == nil {
			t.Error("accepted invalid input")
		}
		checkDisk(t, path, "a\r\n")
	}
	if _, err := Save(dir, "file", version("a\r\n"), strings.Repeat("\n", maxBytes/2+1)); !errors.Is(err, errSize) {
		t.Fatalf("CRLF expansion exceeds limit: %v", err)
	}
	checkDisk(t, path, "a\r\n")
	write(t, path, strings.Repeat("x", maxBytes))
	if _, err := Read(dir, "file"); err != nil {
		t.Fatalf("exactly 2 MiB: %v", err)
	}
}

func TestRejectUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, ".git", "config")
	write(t, file, "secret")
	for _, path := range []string{
		"", ".", "..", "../file", "sub/../file", "sub//file", "./file",
		"/file", "C:/file", "\\file", "a\\..\\file", "file:stream", "a\x00b",
		".git", ".git/config", ".Git/config", ".git. /config", "GIT~1/config", "sub/.git/config",
	} {
		if _, err := Read(dir, path); !errors.Is(err, errPath) {
			t.Errorf("read %q: %v", path, err)
		}
		if _, err := Save(dir, path, version("secret"), "overwrite"); !errors.Is(err, errPath) {
			t.Errorf("save %q: %v", path, err)
		}
	}
	checkDisk(t, file, "secret")
}

func TestReadOnlyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	write(t, path, "original")
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0600)
	if _, err := Save(dir, "file", version("original"), "overwrite"); err == nil {
		t.Error("overwrote read-only file")
	}
	checkDisk(t, path, "original")
}

func TestRejectSymlinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "real", "file")
	write(t, target, "actual")
	if err := os.Symlink("real", filepath.Join(dir, "alias")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join("real", "file"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	write(t, filepath.Join(outside, "file"), "actual")
	if err := os.Symlink(outside, filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"real", "alias/file", "outside/file", "link"} {
		if _, err := Read(dir, path); err == nil {
			t.Errorf("read %q", path)
		}
		if _, err := Save(dir, path, version("actual"), "overwrite"); err == nil {
			t.Errorf("saved %q", path)
		}
	}
	if _, err := Read(filepath.Join(dir, "alias"), "file"); err == nil {
		t.Error("followed a symlink as worktree root")
	}
	checkDisk(t, target, "actual")
	checkDisk(t, filepath.Join(outside, "file"), "actual")
}

func TestFinalCheckCleansTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	write(t, path, "before")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	before, info, err := readFile(root, "file")
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, "external")
	if err := replace(root, "file", info, before, "mine"); !errors.Is(err, ErrConflict) {
		t.Fatalf("final version check: %v", err)
	}
	checkDisk(t, path, "external")
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("unexpected files after failure: %v, %v", files, err)
	}
}
