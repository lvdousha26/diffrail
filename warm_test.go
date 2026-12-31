package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/review"
)

const firstList = "all&force=1&initial=1"

func warmFixture(t *testing.T) (*app, testClient) {
	t.Helper()
	a := newApp(testRepo(t), false)
	a.warmStart(t.Context())
	w := a.views["all"].warm
	if w == nil || w.first.Path != testFile || !strings.Contains(w.data, "+working") || w.claimed {
		t.Fatalf("missing initial Git preview: %+v", w)
	}
	return a, testClient{handler: a.routes}
}

func TestWarmSingleUse(t *testing.T) {
	a, c := warmFixture(t)
	v := a.views["all"]
	w := v.warm
	// Other views must not claim the all-changes preview.
	staged, _ := c.list(t, "staged&initial=1", false)
	staged.Mode = "staged"
	if !strings.Contains(c.post(t, "patch", staged, 200), "+staged") || w.claimed {
		t.Fatal("staged request used the worktree preview")
	}
	q, tag := c.list(t, firstList, false)
	q.Mode = "all"
	if !w.claimed || tag != v.tag {
		t.Fatal("first list did not reuse the initial snapshot")
	}
	// A cache hit never needs to execute git diff again.
	t.Setenv("PATH", t.TempDir())
	if got := c.post(t, "patch", q, 200); got != w.data || v.warm != nil {
		t.Fatal("warm patch was not consumed exactly once")
	}
	c.post(t, "patch", q, 500)
}

func TestWarmChangedDuringStartup(t *testing.T) {
	a, c := warmFixture(t)
	old := a.views["all"].tag
	runGit(t, a.repo.Dir, "-c", "user.name=Diffrail", "-c", "user.email=test@example.invalid", "commit", "-qam", "external change")
	if err := os.WriteFile(filepath.Join(a.repo.Dir, "new.txt"), []byte("another change"), 0600); err != nil {
		t.Fatal(err)
	}
	response := c.send(t, c.request(t, "GET", "/api/files?mode="+firstList, ""), 200)
	var next review.Snapshot
	if err := json.Unmarshal(response.Body.Bytes(), &next); err != nil {
		t.Fatal(err)
	}
	if len(next.Files) != 1 || next.Files[0].Path != "new.txt" || response.Header().Get("ETag") == old || a.views["all"].warm != nil {
		t.Fatalf("startup missed commit or new file: %+v", next)
	}
}

func TestWarmChangedBytes(t *testing.T) {
	a, c := warmFixture(t)
	q, _ := c.list(t, firstList, false)
	q.Mode = "all"
	name := filepath.Join(a.repo.Dir, testFile)
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	c.post(t, "patch", q, 409)
	fresh, _ := c.list(t, "all&force=1", false)
	fresh.Mode = "all"
	if fresh.Revision == q.Revision || !strings.Contains(c.post(t, "patch", fresh, 200), "+changed") {
		t.Fatal("forced refresh did not load the new bytes")
	}
}

func TestWarmFallbacks(t *testing.T) {
	for _, tc := range []string{"force", "expired", "different-context", "second-list"} {
		t.Run(tc, func(t *testing.T) {
			a, c := warmFixture(t)
			v := a.views["all"]
			w := v.warm
			mode := firstList
			switch tc {
			case "force":
				mode = "all&force=1"
			case "expired":
				w.at = time.Now().Add(-2 * warmLifetime)
			case "second-list":
				c.list(t, firstList, false)
			}
			q, _ := c.list(t, mode, false)
			q.Mode = "all"
			if tc == "different-context" {
				q.Context = 0
			}
			w.data = "wrong preview"
			if got := c.post(t, "patch", q, 200); !strings.Contains(got, "+working") || v.warm != nil {
				t.Fatalf("ineligible preview served: %s", got)
			}
		})
	}
}

func TestWarmRace(t *testing.T) {
	a := newApp(testRepo(t), false)
	c := testClient{handler: a.routes}
	done := make(chan struct{})
	go func() { a.warmStart(t.Context()); close(done) }()
	q, _ := c.list(t, firstList, false)
	q.Mode = "all"
	if !strings.Contains(c.post(t, "patch", q, 200), "+working") {
		t.Fatal("concurrent startup did not serve the current file")
	}
	<-done
	if a.views["all"].warm != nil {
		t.Fatal("late warmup replaced an active view")
	}
}

func TestWarmCanceledOrStatic(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := newApp(testRepo(t), false)
	a.warmStart(ctx)
	if a.views["all"].warm != nil || a.views["all"].tag != "" {
		t.Fatal("canceled startup populated a Git view")
	}
	repo, err := review.NewStatic("Diffrail", "welcome", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	a = newApp(repo, true)
	a.warmStart(t.Context())
	if a.views["all"].warm != nil || a.views["all"].tag != "" {
		t.Fatal("static source needed no background Git work")
	}
}
