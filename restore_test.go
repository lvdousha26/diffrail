package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/lvdousha26/diffrail/internal/full"
	"github.com/lvdousha26/diffrail/internal/profile"
)

func (c testAI) restoreRequest(t *testing.T) map[string]any {
	t.Helper()
	saved := c.settings(t, map[string]any{"action": "save", "baseUrl": c.start["baseUrl"], "model": "test", "key": c.key}, 200)
	return map[string]any{"mode": "all", "tag": c.start["tag"], "lang": "zh", "baseUrl": c.start["baseUrl"],
		"model": "test", "savedId": saved["savedId"]}
}

type restoredTopics struct {
	testAIReply
	Full, Smart, Paper bool
	ContextTokens      int
	Progress           *full.Progress
}

func (c testAI) restore(t *testing.T, q map[string]any) restoredTopics {
	t.Helper()
	body, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	w := c.send(t, c.request(t, "POST", "/api/ai/restore", string(body)), 200)
	var reply restoredTopics
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || bytes.Contains(w.Body.Bytes(), []byte(c.key)) ||
		reply.Cached != (reply.Session != "" && len(reply.Groups) > 0) {
		t.Fatal("invalid restore response")
	}
	return reply
}

func TestRestoreLatestReview(t *testing.T) {
	if !profile.Supported {
		t.Skip("saved profile required")
	}
	cache := tempCache(t)
	repo := testRepo(t)
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeGroups(w, `{"ids":[1],"title":"Value","impact":"One update."}`)
	})
	q := c.restoreRequest(t)
	if c.restore(t, q).Cached || calls.Load() != 0 {
		t.Fatal("cold start created a review")
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatal("restore enabled persistence")
	}
	root := func(id string) map[string]any { return map[string]any{"session": id, "node": "root"} }
	id := c.call(t, "start", q, 200).Session
	c.call(t, "summarize", root(id), 200)
	if c.restore(t, q).Cached || calls.Load() != 1 {
		t.Fatal("restored a memory-only review")
	}
	for _, mode := range []string{"quick", "full", "smart"} {
		start := maps.Clone(q)
		delete(start, "path")
		start["persist"] = true
		if mode != "quick" {
			start["full"] = true
		}
		if mode == "smart" {
			start["smart"], start["contextTokens"], start["path"] = true, 32768, testFile
		}
		id = c.call(t, "start", start, 200).Session
		if mode == "quick" {
			c.call(t, "summarize", root(id), 200)
		} else if p := c.step(t, id, c.plan(t, id).Cursor, 0); p.Phase != "done" {
			t.Fatalf("%s did not finish: %+v", mode, p)
		}
		before := calls.Load()
		c.testClient = client(repo, true)
		q["tag"] = c.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 200).Header().Get("ETag")
		q["path"] = testFile
		r := c.restore(t, q)
		if !r.Cached || len(r.Groups) != 1 || r.Groups[0].Title != "Value" || r.Full != (mode != "quick") ||
			r.Smart != (mode == "smart") || r.Paper || (r.Progress != nil) != r.Full {
			t.Fatalf("%s restore: %+v", mode, r)
		}
		if r.Smart && (r.ContextTokens != 32768 || r.Path != testFile || r.Progress.Strategy != "direct") {
			t.Fatal("wrong smart review settings")
		}
		if p := r.Progress; p != nil && (p.Phase != "done" || p.Covered != 1 || p.Reused != 1 || p.Calls != 0 || p.Spent != 0) {
			t.Fatalf("invalid restored progress: %+v", p)
		}
		if source := c.call(t, "source", map[string]any{"session": r.Session, "node": r.Groups[0].ID}, 200); source.Path != testFile {
			t.Fatal("restored topic lost its source")
		}
		if calls.Load() != before {
			t.Fatal("restore contacted the model")
		}
	}
	files, err := os.ReadDir(cache)
	if err != nil || len(files) == 0 {
		t.Fatal("missing persisted topics")
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(cache, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{c.key, testFile, repo.Dir, "working", q["baseUrl"].(string), q["savedId"].(string)} {
			if bytes.Contains(data, []byte(s)) {
				t.Fatal("sensitive data in cache")
			}
		}
	}
	before := calls.Load()
	global := maps.Clone(q)
	delete(global, "path")
	if r := c.restore(t, global); !r.Cached || r.Path != "" || !r.Full || r.Smart {
		t.Fatal("opening a different file lost the global review")
	}
	for key, value := range map[string]string{"model": "other", "baseUrl": "https://example.invalid", "lang": "en", "savedId": "stale", "tag": "stale", "path": "unknown"} {
		changed := maps.Clone(q)
		changed[key] = value
		if c.restore(t, changed).Cached {
			t.Fatalf("accepted mismatched %s", key)
		}
	}
	bad := maps.Clone(q)
	bad["key"] = c.key
	c.call(t, "restore", bad, 400)
	bad = maps.Clone(q)
	bad["paper"] = true
	c.call(t, "restore", bad, 400)
	body, _ := json.Marshal(q)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 10 {
		w := c.send(t, c.request(t, "POST", "/api/ai/restore", string(body)).WithContext(ctx), 200)
		if !bytes.Contains(w.Body.Bytes(), []byte(`"cached":false`)) {
			t.Fatal("canceled request registered a session")
		}
	}
	if !c.restore(t, q).Cached {
		t.Fatal("failed probes consumed the session slots")
	}
	if err := os.WriteFile(filepath.Join(repo.Dir, testFile), []byte("different\n"), 0600); err != nil {
		t.Fatal(err)
	}
	q["tag"] = c.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 200).Header().Get("ETag")
	if c.restore(t, q).Cached || calls.Load() != before {
		t.Fatal("a miss reused a stale review or contacted the model")
	}
}

const paperRootGroups = `{"title":"Time","impact":"See trial","ids":[1,2],"links":[{"role":"evidence","id":3,"note":"Five runs."}]},{"title":"Scope","impact":"Small study","ids":[3,4]}`

func TestRestoreReadingMode(t *testing.T) {
	if !profile.Supported {
		t.Skip("saved profile required")
	}
	tempCache(t)
	var calls atomic.Int32
	c := newPaperAI(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			writeGroups(w, paperRootGroups)
		} else {
			writeGroups(w, `{"title":"Reading","impact":"Document","ids":[1]}`)
		}
	})
	q := c.restoreRequest(t)
	q["path"] = "study.txt"
	start := maps.Clone(q)
	start["persist"], start["paper"] = true, true
	start["full"], start["smart"], start["contextTokens"] = true, true, 32768
	id := c.call(t, "start", start, 200).Session
	if p := c.step(t, id, c.plan(t, id).Cursor, 0); p.Phase != "done" {
		t.Fatalf("smart paper: %+v", p)
	}
	q["paper"] = false
	if c.restore(t, q).Cached || calls.Load() != 1 {
		t.Fatal("ordinary reading fell back to the paper review")
	}
	start = maps.Clone(q)
	start["persist"] = true
	id = c.call(t, "start", start, 200).Session
	c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200)
	for _, paper := range []bool{true, false} {
		q["paper"] = paper
		r := c.restore(t, q)
		if !r.Cached || r.Paper != paper || r.Smart != paper || len(r.Groups) == 0 ||
			(r.Groups[0].Paper != nil) != paper || paper && r.ContextTokens != 32768 || calls.Load() != 2 {
			t.Fatalf("wrong cached review for paper=%v: %+v", paper, r)
		}
	}
}

func TestRestorePaperDrillDown(t *testing.T) {
	if !profile.Supported {
		t.Skip("saved profile required")
	}
	for _, mode := range []string{"legacy", "quick", "smart"} {
		t.Run(mode, func(t *testing.T) {
			tempCache(t)
			var calls atomic.Int32
			c := newPaperAI(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					writeGroups(w, paperRootGroups)
				} else {
					writeGroups(w, `{"title":"Claim","impact":"Faster","ids":[1]},{"title":"Method","impact":"Index","ids":[2]}`)
				}
			})
			q := c.restoreRequest(t)
			start := maps.Clone(q)
			if mode == "legacy" {
				// An existing v0.8.0 cache has a partition and no root hint.
				start = maps.Clone(c.start)
			}
			start["persist"], start["paper"] = true, true
			if mode == "smart" {
				start["full"], start["smart"], start["contextTokens"] = true, true, 65536
			}
			id := c.call(t, "start", start, 200).Session
			if mode == "smart" {
				if p := c.step(t, id, c.plan(t, id).Cursor, 0); p.Phase != "done" {
					t.Fatalf("smart paper: %+v", p)
				}
			} else {
				c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200)
			}
			q["paper"] = false
			if c.restore(t, q).Cached || calls.Load() != 1 {
				t.Fatal("paper cache overrode ordinary reading")
			}
			delete(q, "paper") // Old callers did not send a reading preference.
			drill := func() map[string]any {
				t.Helper()
				r := c.restore(t, q)
				if !r.Cached || !r.Paper || len(r.Groups) != 2 || !r.Groups[0].Expandable || r.Groups[0].Paper == nil ||
					len(r.Groups[0].Paper.Links) == 0 || r.Groups[0].Paper.Links[0].Line != 5 {
					t.Fatalf("paper not rebound: %+v", r)
				}
				return map[string]any{"session": r.Session, "node": r.Groups[0].ID, "cacheOnly": true}
			}
			child := drill()
			q["paper"] = true
			body, _ := json.Marshal(child)
			w := c.send(t, c.request(t, "POST", "/api/ai/summarize", string(body)), 200)
			if !bytes.Contains(w.Body.Bytes(), []byte(`"miss":true`)) || calls.Load() != 1 {
				t.Fatal("uncached child was not gated")
			}
			child["cacheOnly"] = false
			c.call(t, "summarize", child, 200)
			if r := c.call(t, "summarize", drill(), 200); !r.Cached || len(r.Groups) != 2 || calls.Load() != 2 {
				t.Fatal("cached child not reused")
			}
			c.call(t, "cache/clear", map[string]any{"all": true}, 204)
			if c.restore(t, q).Cached || calls.Load() != 2 {
				t.Fatal("cleared topics reappeared")
			}
		})
	}
}
