package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lvdousha26/diffrail/internal/profile"
	"github.com/lvdousha26/diffrail/internal/provider"
)

func levelsReply(w http.ResponseWriter, topics string, leaves int, paper bool) {
	var rows []string
	// Deliberately reverse the leaf list. Position is not an item ID.
	for id := leaves; id > 0; id-- {
		link := ""
		if paper && id == 3 {
			link = `,"links":[{"role":"evidence","id":3,"note":"Five runs."}]`
		}
		rows = append(rows, fmt.Sprintf(`{"ids":[%d],"title":"Leaf %d","impact":"Specific evidence."%s}`, id, id, link))
	}
	response := `{"groups":[` + strings.Join(rows, ",") + `],"topics":[` + topics + `]}`
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":132}}`, response)
}

func TestQuickLevels(t *testing.T) {
	cache := tempCache(t)
	repo := testRepo(t)
	for name, value := range map[string]string{"middle.txt": "private_sample\n", "z.txt": strings.Repeat("work()\n", 100)} {
		if err := os.WriteFile(filepath.Join(repo.Dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const parents = `{"ids":[3,1],"title":"Stability","impact":"Retries are bounded."},{"ids":[2],"title":"Correctness","impact":"Total stays accurate."}`
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct{ Messages []struct{ Content string } }
		var in struct{ Items []provider.Item }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &in) != nil || len(in.Items) != 3 {
			t.Error("wrong input count")
			return
		}
		if strings.HasPrefix(req.Messages[0].Content, "TREE.") {
			levelsReply(w, parents, 3, false)
			return
		}
		if strings.Contains(req.Messages[1].Content, "private_sample") || !strings.Contains(req.Messages[1].Content, "work()") {
			t.Error("third layer escaped the selected file")
		}
		writeGroups(w, parents)
	})
	c.start["persist"], c.start["twoLevels"] = true, true
	root := func(start map[string]any, cached bool) (string, []topic) {
		t.Helper()
		id := c.call(t, "start", start, 200).Session
		summary := c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200)
		if summary.Cached != cached || (cached && summary.Usage != nil) || (!cached && (summary.Usage == nil || summary.Usage.Total != 132)) {
			t.Fatalf("unexpected accounting: %+v", summary)
		}
		g := summary.Groups
		if len(g) != 2 || len(g[0].Groups) != 2 || !g[1].Expandable || len(g[1].Groups) != 1 || g[1].Groups[0].Path != "middle.txt" {
			t.Fatalf("missing embedded topics: %+v", g)
		}
		return id, g
	}
	id, g := root(c.start, false)
	first := g[0].Groups[0]
	if first.Title != "Leaf 3" || first.Path != "z.txt" || !first.Expandable || g[0].Groups[1].Expandable || g[0].Groups[1].Path != testFile {
		t.Fatalf("wrong leaf bindings: %+v", g)
	}
	child := c.call(t, "summarize", map[string]any{"session": id, "node": g[0].ID}, 200)
	if !child.Cached || len(child.Groups) != 2 || child.Groups[0].ID != first.ID || calls.Load() != 1 {
		t.Fatal("opening a parent should reuse its existing child IDs")
	}
	view := c.call(t, "source", map[string]any{"session": id, "node": g[0].Groups[1].ID}, 200)
	if view.Path != testFile || len(view.Lines) != 2 || view.Lines[1].Text != "working" {
		t.Fatal("nested source mismatch")
	}
	files, err := os.ReadDir(cache)
	if err != nil || len(files) != 1 {
		t.Fatal("expected one combined cache entry")
	}
	body, err := os.ReadFile(filepath.Join(cache, files[0].Name()))
	if err != nil || !bytes.Contains(body, []byte("Leaf 3")) || !bytes.Contains(body, []byte("Stability")) {
		t.Fatal("incomplete cached levels")
	}
	for _, private := range []string{c.key, first.ID, "middle.txt", repo.Dir, "private_sample", "work()"} {
		if bytes.Contains(body, []byte(private)) {
			t.Fatal("cache retained credentials, input or handles")
		}
	}
	third := c.call(t, "summarize", map[string]any{"session": id, "node": first.ID}, 200)
	if third.Cached || len(third.Groups) != 2 || calls.Load() != 2 {
		t.Fatal("expected one ordinary third-level request")
	}
	next := maps.Clone(c.start)
	delete(next, "key")
	delete(next, "model")
	delete(next, "baseUrl")
	next["session"] = id
	_, items := root(next, true)
	if items[0].Groups[0].ID == first.ID {
		t.Fatal("live session retained old handles")
	}
	c.testClient = client(repo, true)
	c.start["tag"] = c.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 200).Header().Get("ETag")
	_, items = root(c.start, true)
	if calls.Load() != 2 || items[0].Groups[0].ID == first.ID {
		t.Fatal("restart lost cache or reused stale handles")
	}
	c.start["lang"] = "en"
	root(c.start, false)
	if calls.Load() != 3 {
		t.Fatal("languages shared the same tree")
	}
}

func TestQuickLevelsStartup(t *testing.T) {
	if !profile.Supported {
		t.Skip("requires a saved profile")
	}
	tempCache(t)
	var calls atomic.Int32
	c := newPaperAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		levelsReply(w, paperRootGroups, 4, true)
	})
	restore := c.restoreRequest(t)
	restore["paper"] = true
	start := maps.Clone(restore)
	start["startup"], start["persist"], start["twoLevels"] = true, true, true
	c.call(t, "start", start, 422) // No automatic grant.
	toggle := map[string]any{"action": "startup", "autoOpen": true, "expectedId": start["savedId"]}
	c.settings(t, toggle, 200)
	for key, value := range map[string]any{"twoLevels": false, "persist": false, "full": true, "session": "existing", "key": c.key, "savedId": ""} {
		bad := maps.Clone(start)
		bad[key] = value
		c.call(t, "start", bad, 400)
	}
	id := c.call(t, "start", start, 200).Session
	root := map[string]any{"session": id, "node": "root"}
	toggle["autoOpen"] = false
	c.settings(t, toggle, 200)
	c.call(t, "summarize", root, 403)
	if calls.Load() != 0 {
		t.Fatal("retired permission was used")
	}
	toggle["autoOpen"] = true
	c.settings(t, toggle, 200)
	tree := c.call(t, "summarize", root, 200)
	if len(tree.Groups) != 2 || len(tree.Groups[1].Groups) != 2 {
		t.Fatal("missing paper leaves")
	}
	leaf := tree.Groups[1].Groups[0]
	if leaf.Paper == nil || len(leaf.Paper.Links) == 0 || leaf.Paper.Links[0].Line != 5 || tree.Groups[0].Paper.Links[0].Line != 5 {
		t.Fatalf("wrong source binding: %+v", tree.Groups)
	}
	toggle["autoOpen"] = false
	c.settings(t, toggle, 200)
	for _, two := range []bool{false, true} {
		restore["twoLevels"] = two
		got := c.restore(t, restore)
		if !got.Cached || len(got.Groups) != 2 || len(got.Groups[1].Groups) != 2 || got.Groups[1].Groups[0].ID == leaf.ID ||
			got.Groups[1].Groups[0].Paper.Links[0].Line != 5 || calls.Load() != 1 {
			t.Fatalf("restoring the paper after opt-out: %+v", got)
		}
	}
}

func TestQuickLevelsRestoreOlderReviews(t *testing.T) {
	if !profile.Supported {
		t.Skip("requires a saved profile")
	}
	for _, mode := range []string{"quick", "smart", "full"} {
		t.Run(mode, func(t *testing.T) {
			tempCache(t)
			var calls atomic.Int32
			c := newPaperAI(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if mode == "full" {
					levelsReply(w, paperRootGroups, 4, true)
				} else if n == 1 {
					writeGroups(w, paperRootGroups)
				} else {
					writeGroups(w, `{"title":"Detail","impact":"Specific trial.","ids":[1]},{"title":"Scope","impact":"One data set.","ids":[2]}`)
				}
			})
			q := c.restoreRequest(t)
			q["paper"] = true
			start := maps.Clone(q)
			start["persist"] = true
			if mode != "quick" {
				start["full"] = true
			}
			if mode == "smart" {
				start["smart"], start["contextTokens"] = true, 32768
			}
			id := c.call(t, "start", start, 200).Session
			var groups []topic
			if mode == "quick" {
				groups = c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200).Groups
			} else {
				groups = c.step(t, id, c.plan(t, id).Cursor, 0).Groups
			}
			q["twoLevels"] = true
			if len(groups) != 2 {
				t.Fatalf("bad setup: %+v", groups)
			}
			if mode != "full" {
				if c.restore(t, q).Cached || calls.Load() != 1 {
					t.Fatal("missing children passed as a complete tree or triggered generation")
				}
				for _, g := range groups {
					c.call(t, "summarize", map[string]any{"session": id, "node": g.ID}, 200)
				}
			}
			total := calls.Load()
			got := c.restore(t, q)
			if !got.Cached || len(got.Groups) != 2 {
				t.Fatalf("missing top level: %+v", got)
			}
			for _, g := range got.Groups {
				if len(g.Groups) != 2 {
					t.Fatalf("missing level two: %+v", g)
				}
				r := c.call(t, "summarize", map[string]any{"session": got.Session, "node": g.ID}, 200)
				if !r.Cached || len(r.Groups) != 2 || r.Groups[0].ID != g.Groups[0].ID {
					t.Fatal("second layer was not bound to restored session")
				}
			}
			if calls.Load() != total {
				t.Fatal("restoring an existing review spent model calls")
			}
		})
	}
}
