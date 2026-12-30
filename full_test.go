package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/provider"
)

type testProgress struct {
	Phase, Strategy                string
	Cursor, Total, Covered, Reused int
	Skipped, Failed, Estimate      int
	Calls, Spent                   int
	Groups                         []topic
}

func (c testAI) progress(t *testing.T, endpoint string, body map[string]any) testProgress {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := c.send(t, c.request(t, "POST", "/api/ai/"+endpoint, string(b)), 200)
	var p testProgress
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || strings.Contains(w.Body.String(), c.key) {
		t.Fatalf("invalid or unsafe %s response: %v", endpoint, err)
	}
	return p
}

func (c testAI) plan(t *testing.T, id string) testProgress {
	t.Helper()
	for range 50 {
		p := c.progress(t, "plan", map[string]any{"session": id})
		if p.Phase == "ready" {
			return p
		}
		if p.Phase != "scan" {
			t.Fatalf("unexpected plan: %+v", p)
		}
	}
	t.Fatal("scan never completed")
	return testProgress{}
}

func (c testAI) step(t *testing.T, id string, cursor, budget int) testProgress {
	t.Helper()
	return c.progress(t, "step", map[string]any{"session": id, "cursor": cursor, "budget": budget})
}

// Compare every branch with its descendants. The mock deliberately interleaves
// hunks so a source view implemented with one bounding range cannot pass.
func (c testAI) fullSource(t *testing.T, id string, groups []topic) []string {
	t.Helper()
	if len(groups) == 0 || len(groups) > 4 {
		t.Fatalf("invalid topic count: %d", len(groups))
	}
	var all []string
	for _, g := range groups {
		q := map[string]any{"session": id, "node": g.ID}
		var lines []string
		for i := range g.Files {
			q["file"] = i
			page := c.call(t, "source", q, 200)
			for _, line := range page.Lines {
				lines = append(lines, line.Text)
			}
		}
		slices.Sort(lines)
		if g.Expandable {
			delete(q, "file")
			child := c.call(t, "summarize", q, 200)
			if !child.Cached || !slices.Equal(lines, c.fullSource(t, id, child.Groups)) {
				t.Fatalf("incorrect branch source or uncached drilldown: %+v", g)
			}
		} else if g.Added != 1 || len(lines) != 1+g.Deleted || !slices.Contains(lines, "raw_change_"+strings.TrimPrefix(g.Title, "memo ")) {
			t.Fatalf("wrong block for %q: %v", g.Title, lines)
		}
		all = append(all, lines...)
	}
	slices.Sort(all)
	return all
}

func TestFullCoverage(t *testing.T) {
	repo := testRepo(t)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo.Dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const guard = "if (!checkWritePermission()) return;"
	var before, after strings.Builder
	var expected []string
	for i := range 24 {
		old, added := fmt.Sprintf("old_%02d", i), fmt.Sprintf("raw_change_%02d", i)
		if i == 12 {
			old = guard
		}
		fmt.Fprintf(&before, "%s\nunchanged_%02d\n", old, i)
		fmt.Fprintf(&after, "%s\nunchanged_%02d\n", added, i)
		expected = append(expected, old, added)
	}
	write(testFile, before.String())
	runGit(t, repo.Dir, "--literal-pathspecs", "add", testFile)
	runGit(t, repo.Dir, "-c", "user.name=Diffrail", "-c", "user.email=test@example.invalid", "commit", "-qm", "before")
	write(testFile, after.String())
	write("start.txt", "raw_change_24\n")
	write("end.txt", "raw_change_25\n")
	write(".env", "do_not_send")
	write("blob.bin", "\x00do_not_send")
	runGit(t, repo.Dir, "add", "-f", ".env", "blob.bin")
	// The invalid tail disqualifies even blocks already scanned for this file.
	write("partial.txt", strings.Repeat("do_not_send\n", 1024)+"\xff")
	expected = append(expected, "raw_change_24", "raw_change_25")
	slices.Sort(expected)

	const blocks = 26
	var calls, sent, guards, merges atomic.Int32
	var failedBatch atomic.Value
	var recursive atomic.Bool
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct{ Messages []struct{ Content string } }
		var input struct{ Items []provider.Item }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &input) != nil {
			t.Error("invalid model request")
			return
		}
		system, data := req.Messages[0].Content, req.Messages[1].Content
		n := len(input.Items)
		if n < 1 || n > 12 || strings.Contains(data, "do_not_send") {
			t.Error("unsafe or oversized batch")
			return
		}
		var groups []provider.Group
		switch {
		case strings.Contains(system, "BLOCKS"):
			sent.Add(int32(n))
			for _, item := range input.Items {
				if strings.Contains(item.Evidence, guard) {
					guards.Add(1)
				}
				_, index, ok := strings.Cut(item.Evidence, "+raw_change_")
				if !ok || item.Partial {
					t.Errorf("unexpected block %q", item.Evidence)
					return
				}
				groups = append(groups, provider.Group{Title: "memo " + index, Impact: "Changed behavior", IDs: []int{item.ID}})
			}
			slices.Reverse(groups)
		case strings.Contains(system, "MERGE"):
			if n < 5 || !strings.Contains(data, "memo") || strings.Contains(data, "raw_change_") || strings.Contains(data, guard) {
				t.Error("merge must consume only child summaries")
			}
			switch merges.Add(1) {
			case 1:
				failedBatch.Store(data)
				writeGroups(w, "")
				return
			case 2:
				if failedBatch.Load() != data {
					t.Error("merge retry changed its inputs")
				}
			}
			if strings.Contains(data, "memo topic") {
				recursive.Store(true)
			}
			groups = make([]provider.Group, (n+3)/4)
			for i, item := range input.Items {
				g := &groups[i%len(groups)]
				g.Title, g.Impact = fmt.Sprintf("memo topic %d", i), "Combined changes"
				g.IDs = append(g.IDs, item.ID)
			}
		default:
			t.Error("full mode used a sampling prompt")
			return
		}
		b, err := json.Marshal(groups)
		if err != nil {
			t.Error(err)
			return
		}
		writeGroups(w, string(b[1:len(b)-1]))
	})
	c.start["full"] = true
	id := c.call(t, "start", c.start, 200).Session
	defer func() { c.call(t, "forget", map[string]any{"session": id}, 204) }()
	plan := c.plan(t, id)
	if plan.Strategy != "batch" || plan.Total != blocks || plan.Skipped != 3 || plan.Estimate < 1 || plan.Reused != 0 || calls.Load() != 0 {
		t.Fatalf("bad local plan: %+v", plan)
	}
	paused := c.step(t, id, plan.Cursor, 1)
	if paused.Phase != "budget" || paused.Cursor != plan.Cursor || paused.Spent != 0 || calls.Load() != 0 {
		t.Fatal("underfunded request was sent")
	}
	retried := false
	finish := func(p testProgress) testProgress {
		t.Helper()
		for range 50 {
			// The initial 26 blocks fit in three parallel packets. Subsequent
			// merges, retries and the one changed block each need just one call.
			want := 1
			if p.Strategy == "cached" {
				want = 0
			} else if p.Covered == 0 {
				want = 3
			}
			previous, count := p.Cursor, calls.Load()
			p = c.step(t, id, previous, 0)
			if int(calls.Load()-count) != want || p.Cursor != previous+want || p.Calls != p.Cursor || p.Spent != p.Calls*123 {
				t.Fatalf("expected %d requests after cursor %d, got %+v", want, previous, p)
			}
			// A cursor inside a multi-packet step must not resend a packet.
			count = calls.Load()
			for cursor := previous; cursor < p.Cursor; cursor++ {
				duplicate := c.step(t, id, cursor, 0)
				if duplicate.Cursor != p.Cursor || duplicate.Spent != p.Spent || duplicate.Phase != p.Phase || calls.Load() != count {
					t.Fatalf("replayed cursor %d advanced twice: %+v", cursor, duplicate)
				}
			}
			switch p.Phase {
			case "error":
				if retried || merges.Load() != 1 || len(p.Groups) != 0 {
					t.Fatalf("unexpected failure: %+v", p)
				}
				retried = true
			case "done":
				if p.Covered != blocks || p.Failed != 0 || len(p.Groups) < 2 {
					t.Fatalf("incomplete result: %+v", p)
				}
				return p
			case "blocks", "merge":
			default:
				t.Fatalf("unexpected step: %+v", p)
			}
		}
		t.Fatal("full summary never finished")
		return p
	}
	done := finish(paused)
	if sent.Load() != blocks || guards.Load() != 1 || !recursive.Load() || !retried {
		t.Fatal("missing or repeated blocks, or no recursive merge and retry")
	}
	count := calls.Load()
	if got := c.fullSource(t, id, done.Groups); !slices.Equal(got, expected) || calls.Load() != count {
		t.Fatalf("incomplete source or extra calls: %v", got)
	}

	restart := func(tag string) testProgress {
		t.Helper()
		id = c.call(t, "start", map[string]any{"session": id, "mode": "all", "tag": tag, "lang": "zh", "full": true}, 200).Session
		return c.plan(t, id)
	}
	cached := restart(c.start["tag"].(string))
	if cached.Strategy != "cached" || cached.Reused != blocks || cached.Estimate != 0 || calls.Load() != count {
		t.Fatalf("unchanged review should be free: %+v", cached)
	}
	done = finish(cached)
	if calls.Load() != count {
		t.Fatal("reopening an unchanged review resubmitted summaries")
	}

	write(testFile, strings.Replace(after.String(), "raw_change_12", "raw_change_12_v2", 1))
	tag := c.send(t, c.request(t, "GET", "/api/files?mode=all&force=1", ""), 200).Header().Get("ETag")
	stale := map[string]any{"session": id, "cursor": done.Cursor, "budget": 0}
	c.call(t, "step", stale, 409)
	next := restart(tag)
	c.call(t, "step", stale, 410)
	if next.Strategy != "batch" || next.Reused != blocks-1 || next.Estimate >= plan.Estimate || calls.Load() != count {
		t.Fatalf("expected reuse of every unchanged block: %+v", next)
	}
	finish(next)
	if sent.Load() != blocks+1 || guards.Load() != 2 {
		t.Fatal("expected only the changed permission check to be resent")
	}
}

func TestFullCancelAndRetry(t *testing.T) {
	var calls atomic.Int32
	started, done := make(chan struct{}), make(chan struct{})
	c := mockAI(t, testRepo(t), func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		switch calls.Add(1) {
		case 1:
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("cancellation did not reach the provider")
			}
		case 2:
			writeGroups(w, `{"title":"Duplicate","impact":"Bad result","ids":[1,1]}`)
		default:
			writeGroups(w, `{"title":"Update","impact":"Replaces the previous value","ids":[1]}`)
		}
	})
	c.start["full"] = true
	id := c.call(t, "start", c.start, 200).Session
	defer c.call(t, "forget", map[string]any{"session": id}, 204)
	p := c.plan(t, id)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := c.request(t, "POST", "/api/ai/step", fmt.Sprintf(`{"session":%q,"cursor":%d,"budget":0}`, id, p.Cursor))
	go func() {
		defer close(done)
		c.handler.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("request never reached provider")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("step did not stop")
	}
	p = c.step(t, id, c.plan(t, id).Cursor, 0)
	if p.Phase != "error" || p.Covered != 0 || p.Failed != 1 || len(p.Groups) != 0 || calls.Load() != 2 {
		t.Fatalf("invalid group counted or retried automatically: %+v", p)
	}
	p = c.step(t, id, p.Cursor, 0)
	if p.Phase != "done" || p.Covered != 1 || p.Failed != 0 || calls.Load() != 3 {
		t.Fatalf("did not recover after retry: %+v", p)
	}
}
