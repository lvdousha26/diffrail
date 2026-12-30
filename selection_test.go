package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/intake"
	"github.com/lvdousha26/diffrail/internal/pull"
)

func TestOpenSelection(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	file := func(name, body string) string {
		path := filepath.Join(base, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	before, after := file("before.txt", "alpha\n"), file("after.md", "beta\n")
	for _, tc := range []struct {
		args    []string
		project bool
		kind    string
		files   int
		want    error
	}{
		{nil, false, "welcome", 0, nil},
		{nil, true, "project", 2, nil},
		{[]string{base}, false, "project", 2, nil},
		{[]string{before}, false, "document", 1, nil},
		{[]string{before, after}, false, "compare", 1, nil},
		{[]string{base, base}, false, "compare", 0, nil},
		{[]string{base, before}, false, "", 0, intake.ErrInput},
		{[]string{before, after}, true, "", 0, intake.ErrInput},
		{[]string{"https://example.invalid/repo/pull/1"}, false, "", 0, pull.ErrURL},
	} {
		repo, err := openSelection(t.Context(), tc.args, tc.project)
		if !errors.Is(err, tc.want) {
			t.Errorf("open %v: %v", tc.args, err)
			continue
		}
		if err != nil {
			continue
		}
		got, err := repo.Scan(t.Context(), "all")
		if err != nil || got.Kind != tc.kind || len(got.Files) != tc.files {
			t.Errorf("open %v: %v %v", tc.args, got, err)
		}
	}
	if _, err := openSelection(t.Context(), []string{before}, true); err == nil {
		t.Fatal("--project accepted a file")
	}
	runGit(t, base, "init", "-q", "--template=")
	repo, err := openSelection(t.Context(), nil, false)
	if err != nil || repo.Kind != "" {
		t.Fatalf("Git selection: %v %v", repo, err)
	}
	repo, err = openSelection(t.Context(), []string{base}, true)
	if err != nil || repo.Kind != "project" {
		t.Fatalf("forced project: %v %v", repo, err)
	}
}

func TestBrokenGitNeverFallsBackToWholeProject(t *testing.T) {
	bare := t.TempDir()
	runGit(t, bare, "init", "--bare", "-q", "--template=")
	if repo, err := openSelection(t.Context(), []string{bare}, false); err == nil || repo != nil {
		t.Fatal("Git metadata read as a project")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if repo, err := openSelection(t.Context(), []string{dir}, false); err == nil || repo != nil {
		t.Fatal("broken worktree became a project")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if repo, err := openSelection(ctx, []string{dir}, false); err == nil || repo != nil {
		t.Fatal("ignored cancel")
	}
}

func TestManagedViewer(t *testing.T) {
	for _, tc := range []struct {
		input string
		calls int
	}{
		{"", 1}, {"open\nopen\r\n", 3}, {"open\nanything\nopen\n", 2}, {strings.Repeat("open", 10) + "\n", 1},
	} {
		calls := 0
		stopped := make(chan struct{})
		var output strings.Builder
		if err := manage(strings.NewReader(tc.input), &output, func() error { calls++; return nil }, func() { close(stopped) }); err != nil {
			t.Fatal(err)
		}
		select {
		case <-stopped:
		case <-time.After(2 * time.Second):
			t.Fatal("stdin EOF did not stop viewer")
		}
		if calls != tc.calls || output.String() != "ready\n" {
			t.Errorf("got %d launches and %q", calls, output.String())
		}
	}
	var output strings.Builder
	if err := manage(strings.NewReader(""), &output, func() error { return io.ErrClosedPipe }, func() { t.Error("started after open failure") }); err == nil || output.Len() > 0 {
		t.Fatal("false ready signal on launcher failure")
	}
}
