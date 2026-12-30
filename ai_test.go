package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

type testAI struct {
	testClient
	start map[string]any
	key   string
}

type testAIReply struct {
	outline.Page
	Session string
	Skipped int
	Cached  bool
	Usage   *provider.Usage
	Groups  []topic
}

// Only the loopback mock receives the generated credential. The local session
// must never echo it, even if the upstream server includes it in an error.
func mockAI(t *testing.T, repo *review.Repo, handler http.HandlerFunc) testAI {
	t.Helper()
	key := rand.Text()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/v1/chat/completions" {
			t.Error("wrong credentials or endpoint")
		}
		handler(w, r)
	}))
	t.Cleanup(upstream.Close)
	c := client(repo, true)
	tag := c.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 200).Header().Get("ETag")
	return testAI{c, map[string]any{
		"mode": "all", "tag": tag, "lang": "zh",
		"baseUrl": upstream.URL + "/v1", "model": "test", "key": key,
	}, key}
}

func (c testAI) call(t *testing.T, endpoint string, body map[string]any, status int) testAIReply {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := c.send(t, c.request(t, "POST", "/api/ai/"+endpoint, string(b)), status)
	if strings.Contains(w.Body.String(), c.key) {
		t.Fatal("credential leaked to browser")
	}
	var reply testAIReply
	if status != 204 {
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
	}
	return reply
}

func writeGroups(w http.ResponseWriter, groups string) {
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":123}}`, `{"groups":[`+groups+`]}`)
}

func TestAIReview(t *testing.T) {
	repo := testRepo(t)
	secret := rand.Text()
	for name, text := range map[string]string{
		".env": "API_KEY=" + secret, ".env.local": secret, "blob.bin": "\x00" + secret,
		"notes.md": "additional notes\n", "worker.go": `password = "` + secret + `"`,
	} {
		if err := os.WriteFile(filepath.Join(repo.Dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, repo.Dir, "add", "-f", ".env", ".env.local", "blob.bin", "notes.md", "worker.go")
	// Only the old name of this rename looks sensitive.
	runGit(t, repo.Dir, "-c", "user.name=Diffrail", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture", "--only", "--", ".env.local")
	runGit(t, repo.Dir, "mv", ".env.local", "public.txt")

	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		input := string(b)
		if err != nil || strings.Contains(input, secret) || strings.Contains(input, ".env") || strings.Contains(input, "public.txt") || strings.Contains(input, "blob.bin") {
			t.Error("unreadable request or unfiltered sensitive data")
		}
		groups := `{"title":"更新工作区","impact":"工作区值变为 working。","ids":[1]}`
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(input, "working") || strings.Contains(input, "worker.go") || strings.Contains(input, "notes.md") {
				t.Error("selected file scope ignored")
			}
		case 2:
			if !strings.Contains(input, "working") || !strings.Contains(input, "[REDACTED]") || !strings.Contains(input, "additional notes") {
				t.Error("missing evidence for all changes")
			}
			groups += `,{"title":"补充说明与配置","impact":"新增两个文件。","ids":[2,3]}`
		case 3:
			if strings.Contains(input, testFile) || !strings.Contains(input, "worker.go") || !strings.Contains(input, "notes.md") {
				t.Error("recursive request escaped its parent group")
			}
			groups = `{"title":"新增说明","impact":"包含补充说明。","ids":[1]},{"title":"配置字段","impact":"新增密码字段。","ids":[2]}`
		default:
			t.Error("unexpected upstream call")
		}
		writeGroups(w, groups)
	})
	c.start["path"] = "public.txt"
	c.call(t, "start", c.start, 422)
	c.start["path"] = testFile
	one := c.call(t, "start", c.start, 200)
	if one.Session == "" || one.Files != 1 || calls.Load() != 0 {
		t.Fatal("starting a review must only prepare local state")
	}
	root := map[string]any{"session": one.Session, "node": "root"}
	res := c.call(t, "summarize", root, 200)
	if res.Cached || res.Usage == nil || res.Usage.Total != 123 || len(res.Groups) != 1 {
		t.Fatalf("incorrect summary: %+v", res)
	}
	g := res.Groups[0]
	if g.ID == "" || g.Path != testFile || g.Added != 1 || g.Deleted != 1 || g.Title == "" || g.Impact == "" {
		t.Fatalf("wrong group: %+v", g)
	}
	cached := c.call(t, "summarize", root, 200)
	if !cached.Cached || cached.Usage != nil || len(cached.Groups) != 1 || cached.Groups[0].ID != g.ID {
		t.Fatal("reopening a summary should reuse the same links without new usage")
	}
	leaf := map[string]any{"session": one.Session, "node": g.ID}
	c.call(t, "summarize", leaf, 422)
	leaf["file"] = 1
	c.call(t, "source", leaf, 400)
	leaf["file"] = 0
	source := c.call(t, "source", leaf, 200)
	if source.Path != testFile || len(source.Lines) != 2 || source.Lines[0].Text != "base" || source.Lines[1].Text != "working" || calls.Load() != 1 {
		t.Fatal("source should show the local lines with no new upstream request")
	}

	reuse := map[string]any{"session": one.Session, "mode": "all", "tag": c.start["tag"], "lang": "zh", "baseUrl": "http://127.0.0.1:1"}
	c.call(t, "start", reuse, 400)
	delete(reuse, "baseUrl")
	all := c.call(t, "start", reuse, 200)
	if all.Files != 3 || all.Skipped != 3 || all.Session == one.Session {
		t.Fatalf("unexpected scope: %+v", all)
	}
	c.call(t, "summarize", root, 410)
	root["session"] = all.Session
	res = c.call(t, "summarize", root, 200)
	if len(res.Groups) != 2 || !res.Groups[1].Expandable || calls.Load() != 2 {
		t.Fatal("expected one request for the overview")
	}
	root["node"] = res.Groups[1].ID
	child := c.call(t, "summarize", root, 200)
	if len(child.Groups) != 2 || calls.Load() != 3 {
		t.Fatal("wrong number of child groups or calls")
	}
	root["node"] = child.Groups[1].ID
	local := c.call(t, "source", root, 200)
	if local.Path != "worker.go" || len(local.Lines) != 1 || !strings.Contains(local.Lines[0].Text, secret) {
		t.Fatal("redaction must not modify the local source view")
	}
	c.call(t, "forget", map[string]any{"session": all.Session}, 204)
	c.call(t, "summarize", root, 410)
	c.call(t, "source", root, 410)
}

func TestAIScopeRefresh(t *testing.T) {
	repo := testRepo(t)
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		writeGroups(w, `{"title":"Update text","impact":"Replaces the previous line.","ids":[1]}`)
	})
	open := func(mode, tag, path string) map[string]any {
		t.Helper()
		c.start["mode"], c.start["tag"], c.start["path"] = mode, tag, path
		id := c.call(t, "start", c.start, 200).Session
		t.Cleanup(func() { c.call(t, "forget", map[string]any{"session": id}, 204) })
		res := c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200)
		if len(res.Groups) != 1 {
			t.Fatal("expected a single change")
		}
		return map[string]any{"session": id, "node": res.Groups[0].ID}
	}
	_, stagedTag := c.list(t, "staged", true)
	allTag := c.start["tag"].(string)
	selected := open("all", allTag, testFile)
	staged := open("staged", stagedTag, "")
	refresh := func() string {
		return c.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 200).Header().Get("ETag")
	}
	root := map[string]any{"session": selected["session"], "node": "root"}
	if err := os.WriteFile(filepath.Join(repo.Dir, "unchanged.txt"), []byte("unrelated change\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if refresh() == allTag || !c.call(t, "summarize", root, 200).Cached {
		t.Fatal("unrelated edit should retain the selected file's summary")
	}

	path := filepath.Join(repo.Dir, testFile)
	now := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	refresh()
	if p := c.call(t, "source", selected, 200); len(p.Lines) != 2 || p.Lines[1].Text != "working" {
		t.Fatal("selected source lost after timestamp change")
	}
	if err := os.WriteFile(path, []byte("different revision\n"), 0644); err != nil {
		t.Fatal(err)
	}
	refresh()
	c.call(t, "source", selected, 409)
	c.call(t, "summarize", root, 409)
	if _, tag := c.list(t, "staged", true); tag != stagedTag {
		t.Fatal("worktree edit invalidated the staged comparison")
	}
	if p := c.call(t, "source", staged, 200); len(p.Lines) != 2 || p.Lines[1].Text != "staged" {
		t.Fatal("staged summary pointed at working data")
	}
}

func TestAIValidationAndStaleData(t *testing.T) {
	repo := testRepo(t)
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":11}}`, r.Header.Get("Authorization"))
	})
	req := c.request(t, "POST", "/api/ai/start", "{}")
	req.Header.Del("Authorization")
	c.send(t, req, 401)
	c.send(t, c.request(t, "POST", "/api/ai/start", `{"path":"x","unknown":true}`), 400)
	for _, path := range []string{"unchanged.txt", "../outside", ".git/config"} {
		c.start["path"] = path
		c.call(t, "start", c.start, 409)
	}
	delete(c.start, "path")
	session := c.call(t, "start", c.start, 200).Session
	c.call(t, "source", map[string]any{"session": session, "node": "../outside"}, 404)
	root := map[string]any{"session": session, "node": "root"}
	// An unchanged manual refresh retains the session. A new timestamp on
	// identical content still needs fresh metadata for the next patch read.
	w := c.send(t, c.request(t, "GET", "/api/files?mode=all&force=1", ""), 200)
	if w.Header().Get("ETag") != c.start["tag"] {
		t.Fatal("unchanged manual refresh invalidated the session")
	}
	path := filepath.Join(repo.Dir, testFile)
	now := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	q, tag := c.list(t, "all", true)
	if tag == c.start["tag"] {
		t.Fatal("stale file metadata retained after refresh")
	}
	c.post(t, "patch", q, 200)
	c.call(t, "summarize", root, 409)
	root["session"] = c.call(t, "start", map[string]any{"session": session, "mode": "all", "tag": tag, "lang": "zh"}, 200).Session
	if res := c.call(t, "summarize", root, 502); res.Usage == nil || res.Usage.Total != 11 || len(res.Groups) != 0 {
		t.Fatal("invalid model reply lost usage or produced groups")
	}
	if err := os.WriteFile(path, []byte("new edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c.call(t, "summarize", root, 409)
	c.list(t, "all", true)
	c.start["tag"] = tag
	c.call(t, "start", c.start, 409)
	c.call(t, "summarize", root, 409)
	c.call(t, "forget", map[string]any{"session": root["session"]}, 204)
	if calls.Load() != 1 {
		t.Fatal("upstream contacted for a stale change or retried on error")
	}
}

// Large diffs remain readable offline, even in read-only mode without an AI session.
func TestLocalLines(t *testing.T) {
	repo := testRepo(t)
	path := filepath.Join(repo.Dir, testFile)
	data := strings.Repeat("a long changed line exceeding the preview budget\n", 100_000) + "last\n"
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	c := client(repo, true)
	q, _ := c.list(t, "all", true)
	r := c.request(t, "POST", "/api/lines", "{}")
	r.Header.Del("Authorization")
	c.send(t, r, 401)
	c.post(t, "patch", q, 413)
	page := func(index int) outline.Page {
		t.Helper()
		q.Page = index
		var p outline.Page
		if err := json.Unmarshal([]byte(c.post(t, "lines", q, 200)), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := page(0)
	if first.Total != 100_002 || first.Pages < 2 || len(first.Lines) == 0 || first.Lines[0].Text != "base" {
		t.Fatal("missing deletion or incorrect pagination")
	}
	tail := page(first.Pages - 1).Lines
	if len(tail) == 0 || tail[len(tail)-1].New != 100_001 || tail[len(tail)-1].Text != "last" {
		t.Fatal("missing final line")
	}
	bad := q
	bad.Page = -1
	c.post(t, "lines", bad, 400)
	bad = q
	bad.Path = "../outside"
	c.post(t, "lines", bad, 409)
	if err := os.WriteFile(path, []byte("changed again\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c.post(t, "lines", q, 409)
	c.list(t, "all", true)
	c.post(t, "lines", q, 409)
}

func TestAICancellation(t *testing.T) {
	repo := testRepo(t)
	for _, action := range []string{"stop", "forget"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started, done := make(chan struct{}, 1), make(chan struct{})
			c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				started <- struct{}{}
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
					t.Error("cancellation did not reach provider")
				}
			})
			session := c.call(t, "start", c.start, 200).Session
			req := c.request(t, "POST", "/api/ai/summarize", fmt.Sprintf(`{"session":%q,"node":"root"}`, session))
			go func() {
				defer close(done)
				c.handler.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
			}()
			select {
			case <-started:
			case <-done:
				t.Fatal("request never reached provider")
			}
			// A double click while the provider is busy must not incur a second charge.
			c.call(t, "summarize", map[string]any{"session": session, "node": "root"}, 429)
			if action == "stop" {
				cancel()
			} else {
				c.call(t, "forget", map[string]any{"session": session}, 204)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("summary did not stop")
			}
			if action == "stop" {
				c.call(t, "forget", map[string]any{"session": session}, 204)
			}
		})
	}
}
