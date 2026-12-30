package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAIIncrementalBranches(t *testing.T) {
	t.Run("quick", func(t *testing.T) { checkIncrementalBranches(t, false) })
	t.Run("full", func(t *testing.T) { checkIncrementalBranches(t, true) })
}

func checkIncrementalBranches(t *testing.T, full bool) {
	repo := testRepo(t)
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo.Dir, path), []byte(text+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	// Sorted IDs 1 and 2 are stable. ID 3 is the tracked file that changes.
	stableFiles := []struct{ path, text string }{{"a.txt", "alpha"}, {"b.txt", "beta"}}
	for _, file := range stableFiles {
		write(file.path, file.text)
	}
	write("z.txt", "last")
	if full {
		write("zz.txt", "fifth") // Five blocks require both leaves and parent topics.
	}
	runGit(t, repo.Dir, "add", "-A")

	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct{ Messages []struct{ Content string } }
		var input struct{ Items []struct{ ID int } }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &input) != nil {
			t.Error("invalid model request")
			return
		}
		system, data := req.Messages[0].Content, req.Messages[1].Content
		n := len(input.Items)
		leaves := make([]string, n)
		for i, item := range input.Items {
			leaves[i] = fmt.Sprintf(`{"title":"File %d","impact":"Adds a line","ids":[%d]}`, item.ID, item.ID)
		}
		topics := `{"title":"Stable","impact":"Adds two files","ids":[1,2]},{"title":"Changing","impact":"Edits a file","ids":[3,4%s]}`
		switch {
		case full && n == 5 && strings.HasPrefix(system, "TREE."):
			content := `{"groups":[` + strings.Join(leaves, ",") + `],"topics":[` + fmt.Sprintf(topics, ",5") + `]}`
			fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":123}}`, content)
		case full && n == 1 && strings.HasPrefix(system, "BLOCKS.") && strings.Contains(data, "different revision"),
			!full && n == 2:
			writeGroups(w, strings.Join(leaves, ","))
		case !full && n == 4:
			writeGroups(w, fmt.Sprintf(topics, ""))
		default:
			t.Errorf("unexpected request for %d items", n)
		}
	})
	c.start["full"] = full
	id := c.call(t, "start", c.start, 200).Session
	defer func() { c.call(t, "forget", map[string]any{"session": id}, 204) }()
	node := func(name string) map[string]any { return map[string]any{"session": id, "node": name} }
	summary := func(name string, cached bool, want int32) []topic {
		t.Helper()
		reply := c.call(t, "summarize", node(name), 200)
		if len(reply.Groups) != 2 || reply.Cached != cached || cached && reply.Usage != nil || calls.Load() != want {
			t.Fatalf("wanted cached=%v and %d calls, got %d calls and %+v", cached, want, calls.Load(), reply)
		}
		return reply.Groups
	}
	stable := func(root []topic, cached bool, want int32) {
		t.Helper()
		children := summary(root[0].ID, cached, want)
		for i, file := range stableFiles {
			page := c.call(t, "source", node(children[i].ID), 200)
			if page.Path != file.path || len(page.Lines) != 1 || page.Lines[0].Text != file.text || page.Lines[0].New != 1 {
				t.Fatalf("cached leaf lost its original location: %+v", page)
			}
		}
	}

	var root []topic
	wantCalls := int32(2)
	if full {
		wantCalls = 1
		plan := c.plan(t, id)
		if plan.Strategy != "tree" || plan.Total != 5 || plan.Estimate < 1 || calls.Load() != 0 {
			t.Fatalf("expected a local one-request plan: %+v", plan)
		}
		p := c.step(t, id, plan.Cursor, plan.Estimate)
		if p.Phase != "done" || len(p.Groups) != 2 || p.Covered != 5 || p.Calls != 1 || p.Spent != 123 {
			t.Fatalf("expected a complete tree in one request: %+v", p)
		}
		root = p.Groups
	} else {
		root = summary("root", false, 1)
	}
	stable(root, full, wantCalls)

	write(testFile, "different revision")
	runGit(t, repo.Dir, "add", "-A")
	refresh := func(mode string) string {
		t.Helper()
		return c.send(t, c.request(t, "GET", "/api/files?mode="+mode+"&force=1", ""), 200).Header().Get("ETag")
	}
	tag := refresh("all")
	stable(root, true, wantCalls)
	q := node(root[0].ID)
	q["file"] = 1
	if p := c.call(t, "source", q, 200); p.Path != "b.txt" || len(p.Lines) != 1 || p.Lines[0].Text != "beta" {
		t.Fatalf("wrong file in stable branch: %+v", p)
	}
	c.call(t, "source", node(root[1].ID), 409)
	if calls.Load() != wantCalls {
		t.Fatal("reading an existing snapshot contacted the model")
	}
	if full {
		// Reuse the intact two-file branch, the other two surviving leaves
		// and their source links. Only the changed block goes to the model.
		id = c.call(t, "start", map[string]any{"session": id, "mode": "all", "lang": "zh", "tag": tag, "full": true}, 200).Session
		p := c.plan(t, id)
		if p.Strategy != "batch" || p.Reused != 4 || calls.Load() != wantCalls {
			t.Fatalf("expected four reusable leaves: %+v", p)
		}
		p = c.step(t, id, p.Cursor, 0)
		if p.Phase != "done" || p.Covered != 5 || len(p.Groups) != 4 || p.Groups[0].Title != "Stable" {
			t.Fatalf("incremental review lost the stable subtree: %+v", p)
		}
		stable(p.Groups, true, wantCalls+1)
		return
	}

	reopen := func(mode, lang, tag string) {
		t.Helper()
		id = c.call(t, "start", map[string]any{"session": id, "mode": mode, "lang": lang, "tag": tag}, 200).Session
	}
	reopen("all", "zh", tag)
	stable(summary("root", false, 3), true, 3)
	reopen("all", "zh", tag)
	stable(summary("root", true, 3), true, 3)

	// Use identical input across languages, comparisons and client sessions.
	// A cache keyed only by source text would incorrectly return a hit.
	reopen("all", "en", tag)
	stable(summary("root", false, 4), false, 5)
	staged := refresh("staged")
	reopen("staged", "en", staged)
	stable(summary("root", false, 6), false, 7)
	c.call(t, "forget", map[string]any{"session": id}, 204)
	c.start["lang"], c.start["mode"], c.start["tag"] = "en", "staged", staged
	id = c.call(t, "start", c.start, 200).Session
	stable(summary("root", false, 8), false, 9)
}
