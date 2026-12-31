package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lvdousha26/diffrail/internal/provider"
)

func TestSmartContext(t *testing.T) {
	repo := testRepo(t)
	if err := os.WriteFile(filepath.Join(repo.Dir, "escaped.txt"), []byte(strings.Repeat("\\", 8000)), 0600); err != nil {
		t.Fatal(err)
	}
	c := mockAI(t, repo, func(http.ResponseWriter, *http.Request) { t.Error("unexpected payment during planning") })
	for _, size := range []int{0, 1, 8193, 1048576} {
		c.start["smart"], c.start["full"], c.start["contextTokens"] = true, true, size
		c.call(t, "start", c.start, 400)
	}
	c.start["contextTokens"] = 8192
	c.start["full"] = false
	c.call(t, "start", c.start, 400)
	c.start["full"] = true
	id := c.call(t, "start", c.start, 200).Session
	c.call(t, "plan", map[string]any{"session": id}, 422)
	// The same session can opt into a larger context on a new estimate.
	q := map[string]any{"session": id, "mode": "all", "lang": "en", "tag": c.start["tag"], "smart": true, "full": true, "contextTokens": 65536}
	id = c.call(t, "start", q, 200).Session
	if p := c.plan(t, id); p.Strategy != "direct" || p.Estimate < 8192 {
		t.Fatalf("unexpected prompt estimate %+v", p)
	}
}

func TestSmartRepairAndRefresh(t *testing.T) {
	repo := testRepo(t)
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(repo.Dir, name+".go"), []byte("func "+name+"() {}\n// "+strings.Repeat(name, 400)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		var input struct{ Items []provider.Item }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &input) != nil {
			t.Error("bad request")
			return
		}
		items := input.Items
		switch calls.Add(1) {
		case 1:
			if len(items) != 3 || !strings.Contains(items[0].Evidence, "func a()") {
				t.Error("missing input")
			}
			// A well-formed topic and an ambiguous sibling. The sibling
			// cannot be assigned to block 3 without explicit confirmation.
			writeGroups(w, `{"title":"pair","impact":"kept","ids":["1",2]},{"title":"broken","impact":"lost","ids":[]}`)
		case 2, 3:
			if len(items) != 2 || items[0].Evidence != "kept" || strings.Contains(req.Messages[1].Content, "func a()") || !strings.Contains(items[1].Evidence, "working") {
				t.Error("resent valid code or omitted changed code")
			}
			writeGroups(w, `{"title":"pair","impact":"kept","ids":1},{"title":"edit","impact":"changed","ids":2}`)
		default:
			t.Error("unexpected extra call")
		}
	})
	c.start["full"], c.start["smart"], c.start["contextTokens"] = true, true, 65536
	id := c.call(t, "start", c.start, 200).Session
	if p := c.plan(t, id); p.Strategy != "direct" || p.Total != 3 || calls.Load() != 0 {
		t.Fatalf("unexpected plan %+v", p)
	}
	if p := c.step(t, id, 0, 0); p.Phase != "error" || p.Failed != 1 || p.Spent != 123 || p.Cursor != 1 {
		t.Fatalf("bad error state %+v", p)
	}
	c.step(t, id, 0, 0)
	if p := c.step(t, id, 1, 124); p.Phase != "budget" || calls.Load() != 1 {
		t.Fatalf("retry exceeded budget %+v", p)
	}
	check := func(p testProgress) {
		t.Helper()
		if p.Phase != "done" || p.Covered != 3 || p.Failed != 0 || len(p.Groups) != 2 || p.Groups[0].Files != 2 || !p.Groups[0].Expandable || p.Groups[1].Path != testFile {
			t.Fatalf("lost mapping %+v", p)
		}
		from := c.call(t, "source", map[string]any{"session": id, "node": p.Groups[0].ID, "file": 1}, 200)
		if from.Path != "b.go" || len(from.Lines) != 2 {
			t.Fatalf("invalid source %+v", from)
		}
	}
	p := c.step(t, id, 1, 0)
	check(p)
	if p.Spent != 246 || calls.Load() != 2 {
		t.Fatal("incorrect retry accounting")
	}
	if err := os.WriteFile(filepath.Join(repo.Dir, testFile), []byte("working again\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tag := c.send(t, c.request(t, "GET", "/api/files?mode=all&force=1", ""), 200).Header().Get("ETag")
	c.call(t, "source", map[string]any{"session": id, "node": p.Groups[1].ID}, 409)
	q := map[string]any{"session": id, "mode": "all", "lang": "zh", "tag": tag, "smart": true, "full": true, "contextTokens": 65536}
	id = c.call(t, "start", q, 200).Session
	if p := c.plan(t, id); p.Strategy != "direct" || p.Reused != 2 {
		t.Fatalf("stable branch not reused %+v", p)
	}
	check(c.step(t, id, 0, 0))
	if calls.Load() != 3 {
		t.Fatal("unexpected update cost")
	}
}
