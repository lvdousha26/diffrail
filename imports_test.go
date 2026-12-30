package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/pull"
	"github.com/lvdousha26/diffrail/internal/review"
	"github.com/lvdousha26/diffrail/internal/unified"
)

const documentManifest = `[{"name":"` + testFile + `","paths":["` + testFile + `"]}]`

func (c testClient) upload(t *testing.T, manifest string, data ...string) *http.Request {
	t.Helper()
	var b strings.Builder
	form := multipart.NewWriter(&b)
	if err := form.WriteField("manifest", manifest); err != nil {
		t.Fatal(err)
	}
	for _, text := range data {
		// Only the manifest determines a file's label.
		part, err := form.CreateFormFile("data", "../ignored.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(part, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := c.request(t, "POST", "/api/open", b.String())
	r.Header.Set("Content-Type", form.FormDataContentType())
	return r
}

func (c testClient) inSource(id string) testClient {
	handler := c.handler
	c.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(sourceHeader, id)
		handler.ServeHTTP(w, r)
	})
	return c
}

func (c testClient) openImport(t *testing.T, previous, manifest string, data ...string) string {
	t.Helper()
	r := c.upload(t, manifest, data...)
	r.Header.Set(sourceHeader, previous)
	w := c.send(t, r, 200)
	var res map[string]string
	if json.Unmarshal(w.Body.Bytes(), &res) != nil || len(res) != 1 || res["id"] == "" || res["id"] == previous {
		t.Fatal("open must return only a fresh view ID")
	}
	id := res["id"]
	t.Cleanup(func() { c.inSource(id).send(t, c.request(t, "POST", "/api/close", ""), 204) })
	return id
}

func (c testClient) imported(t *testing.T, name, kind string, count, skipped int) []review.File {
	t.Helper()
	w := c.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 200)
	var list struct {
		review.Snapshot
		Name     string
		ReadOnly bool
	}
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || !list.ReadOnly || list.Name != name ||
		list.Kind != kind || len(list.Files) != count || list.Skipped != skipped ||
		list.Head != "" || list.Branch != "" || strings.Contains(w.Body.String(), "private-content") {
		t.Fatalf("unexpected import metadata: %s", w.Body)
	}
	return list.Files
}

func importQuery(f review.File) fileRequest {
	return fileRequest{Mode: "all", Path: f.Path, Revision: f.Revision, Context: 3}
}

func TestImportIsolatedViews(t *testing.T) {
	c := client(testRepo(t), false)
	root, _ := c.list(t, "all", false)
	doc := c.read(t, root)
	project := `[{"name":"项目","folder":true,"skipped":2,"paths":["` + testFile + `",".env","dist/index.js","bad.txt"]}]`
	first := c.inSource(c.openImport(t, "", project, "private-content A\nsecond\n", "private-content", "generated", "\x00"))
	second := c.inSource(c.openImport(t, "", documentManifest, "private-content B\n"))
	files := first.imported(t, "项目", "project", 1, 5)
	other := second.imported(t, testFile, "document", 1, 0)
	a, b := importQuery(files[0]), importQuery(other[0])
	if a.Path != testFile || b.Path != testFile || !files[0].Reading || files[0].Lines != 2 ||
		files[0].Status != "S" || other[0].Lines != 1 || files[0].Added != 0 {
		t.Fatal("reading view reported a Git edit or used the multipart filename")
	}
	var page outline.Page
	if json.Unmarshal([]byte(first.post(t, "lines", a, 200)), &page) != nil || !page.Reading ||
		len(page.Lines) != 2 || page.Lines[0].Text != "private-content A" || page.Lines[1].New != 2 {
		t.Fatal("imported lines escaped their original document")
	}
	if patch := second.post(t, "patch", b, 200); !strings.Contains(patch, "+private-content B") || strings.Contains(patch, "working") {
		t.Fatal("wrong document preview")
	}
	first.post(t, "patch", b, 409)
	second.post(t, "lines", root, 409)
	c.post(t, "patch", a, 409)
	first.send(t, c.request(t, "GET", "/api/files?mode=staged", ""), 400)
	second.send(t, c.request(t, "GET", "/api/files?mode=unstaged", ""), 400)
	first.post(t, "read", a, 403)
	replacement := "must never be written"
	root.Version, root.Text = doc.Version, &replacement
	first.post(t, "save", root, 403)
	second.post(t, "save", b, 403)

	blocked := c.request(t, "POST", "/api/close", "")
	blocked.Header.Del("Authorization")
	first.send(t, blocked, 401)
	first.post(t, "lines", a, 200)
	first.send(t, c.request(t, "POST", "/api/close", ""), 204)
	first.post(t, "patch", a, 410)
	second.post(t, "patch", b, 200)
	if got := c.read(t, root); got.Text != "working\n" || got.Version != doc.Version {
		t.Fatal("an imported source modified the Git worktree")
	}
}

func TestImportCompareAndPatch(t *testing.T) {
	c := client(&review.Repo{}, false)
	folders := `[{"name":"old","folder":true,"paths":["same","src/x","gone"]},{"name":"new","folder":true,"paths":["src/x","added","same"]}]`
	id := c.openImport(t, "", folders, "keep", "before\n", "left", "after\n", "right", "keep")
	view := c.inSource(id)
	files := view.imported(t, "old → new", "compare", 3, 0)
	for i, expected := range []string{"A added", "D gone", "M src/x"} {
		if files[i].Status+" "+files[i].Path != expected {
			t.Fatalf("wrong folder comparison: %+v", files)
		}
	}
	if got := view.post(t, "patch", importQuery(files[2]), 200); !strings.Contains(got, "\n-before\n+after\n") {
		t.Fatalf("wrong comparison order: %q", got)
	}
	pair := `[{"name":"old.md","paths":["old.md"]},{"name":"new.md","paths":["new.md"]}]`
	id = c.openImport(t, id, pair, "旧版\n", "新版\n")
	next := c.inSource(id)
	f := next.imported(t, "old.md → new.md", "compare", 1, 0)[0]
	if f.OldPath != "old.md" || f.Path != "new.md" || f.Added != 1 || f.Deleted != 1 {
		t.Fatalf("wrong document comparison: %+v", f)
	}
	view.post(t, "patch", importQuery(files[2]), 410)
	const patch = "diff --git a/p.go b/p.go\n--- a/p.go\n+++ b/p.go\n@@ -7 +9 @@ startup\n-old\n+new\n"
	id = c.openImport(t, id, `[{"name":"changes.diff","paths":["changes.diff"]}]`, patch)
	source := c.inSource(id)
	q := importQuery(source.imported(t, "changes.diff", "patch", 1, 0)[0])
	if q.Path != "p.go" || source.post(t, "patch", q, 200) != patch {
		t.Fatal("patch content changed during import")
	}
	var page outline.Page
	if json.Unmarshal([]byte(source.post(t, "lines", q, 200)), &page) != nil ||
		len(page.Lines) != 2 || page.Lines[0].Old != 7 || page.Lines[1].New != 9 {
		t.Fatal("lost original hunk offsets")
	}
}

func TestImportRejections(t *testing.T) {
	c := client(&review.Repo{}, false)
	r := c.upload(t, documentManifest, "local")
	r.Header.Set("Origin", "https://other.invalid")
	c.send(t, r, 403)
	r = c.upload(t, documentManifest, "local")
	r.Header.Del("Authorization")
	c.send(t, r, 401)
	for _, media := range []string{"text/plain", "application/json;=", "multipart/form-data", "multipart/form-data; boundary=missing"} {
		r = c.upload(t, documentManifest, "local")
		r.Header.Set("Content-Type", media)
		c.send(t, r, 422)
	}
	for _, path := range []string{"../x", "/x", "C:/x", `folder\x`, "a/.git/config", "a/\u202eb"} {
		manifest := fmt.Sprintf(`[{"name":"project","folder":true,"paths":[%q]}]`, path)
		c.send(t, c.upload(t, manifest, "private-content"), 422)
	}
	for _, tc := range []struct {
		manifest string
		data     []string
	}{
		{`[]`, nil},
		{`[{},{},{}]`, nil},
		{`[{"name":"project","folder":true,"skipped":-1}]`, nil},
		{`[{"name":"project","folder":true,"paths":["x","x"]}]`, []string{"one", "two"}},
		{`[{"name":"x","paths":["y"]}]`, []string{"text"}},
		{`[{"name":"x","paths":["x"],"root":"other"}]`, []string{"text"}},
		{`[{"name":"x","folder":true},{"name":"y","paths":["y"]}]`, []string{"text"}},
		{`[{"name":"x.patch","paths":["x.patch"]}]`, []string{"private-content"}},
		{documentManifest, nil},
		{documentManifest, []string{"one", "two"}},
		{documentManifest, []string{"\x00private-content"}},
		{documentManifest + "{}", []string{"private-content"}},
	} {
		if w := c.send(t, c.upload(t, tc.manifest, tc.data...), 422); strings.Contains(w.Body.String(), "private-content") {
			t.Fatal("server error reflected source content")
		}
	}
	c.send(t, c.upload(t, `[{"name":"x","folder":true,"paths":[`+strings.Repeat(`"x",`, unified.MaxFiles)+`"x"]}]`), 413)
	c.send(t, c.upload(t, documentManifest, strings.Repeat("\n", unified.MaxLines+1)), 413)
	// A decoder fed a truncated valid JSON prefix must not discard a hidden suffix.
	r = c.upload(t, documentManifest+strings.Repeat(" ", 2<<20)+"{}", "private-content")
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	if w.Code != 413 && w.Code != 422 {
		t.Errorf("oversize manifest accepted: %d", w.Code)
	}
}

func TestImportInvalidPullURLs(t *testing.T) {
	c := client(&review.Repo{}, false)
	// Even if validation regresses, a canceled context prevents transport use.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, link := range []string{"file:///local/path", "http://127.0.0.1:1", "https://github.com.example.invalid/x/y/pull/2", "https://github.com/x/y/pull/0"} {
		r := c.request(t, "POST", "/api/open", fmt.Sprintf(`{"url":%q}`, link))
		w := c.send(t, r.WithContext(ctx), 422)
		if !strings.Contains(w.Body.String(), pull.ErrURL.Error()) {
			t.Fatal("invalid link reached the fetch stage")
		}
	}
	c.send(t, c.request(t, "POST", "/api/open", `{"path":"local.txt"}`), 422)
	c.send(t, c.request(t, "POST", "/api/open", `{"url":"`+strings.Repeat("x", 8193)+`"}`), 422)
}

func TestImportLocalUntilSummarized(t *testing.T) {
	welcome, err := review.NewStatic("Diffrail", "welcome", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	secret := rand.Text()
	var calls atomic.Int32
	root := mockAI(t, welcome, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, err := io.ReadAll(r.Body)
		data := string(b)
		if err != nil || !strings.Contains(data, "selected function") || !strings.Contains(data, "[REDACTED]") ||
			strings.Contains(data, secret) || strings.Contains(data, "other page") || strings.Contains(data, "excluded data") {
			t.Error("unexpected contents sent to the local provider")
		}
		writeGroups(w, `{"title":"Config","impact":"Reads credentials","ids":[1]}`)
	})
	sibling := root
	sibling.testClient = root.inSource(root.openImport(t, "", documentManifest, "other page"))
	tab := root
	manifest := `[{"name":"app","folder":true,"paths":["` + testFile + `",".env"]}]`
	tab.testClient = root.inSource(root.openImport(t, "", manifest, "selected function\npassword = "+secret+"\n", "excluded data"))
	q, tag := tab.list(t, "all", true)
	if !strings.Contains(tab.post(t, "lines", q, 200), secret) {
		t.Fatal("local source did not retain the selected text")
	}
	tab.start["tag"] = tag
	session := tab.call(t, "start", tab.start, 200).Session
	query := map[string]any{"session": session, "node": "root"}
	root.call(t, "summarize", query, 410)
	sibling.call(t, "summarize", query, 410)
	if calls.Load() != 0 {
		t.Fatal("review sent data without an explicit summary request in its tab")
	}
	result := tab.call(t, "summarize", query, 200)
	if calls.Load() != 1 || len(result.Groups) != 1 || !result.Groups[0].Reading {
		t.Fatal("expected one reading summary")
	}
	query["node"] = result.Groups[0].ID
	if page := tab.call(t, "source", query, 200); !page.Reading || len(page.Lines) != 2 || !strings.Contains(page.Lines[1].Text, secret) || calls.Load() != 1 {
		t.Fatal("incorrect local source after review")
	}
}

func TestImportSessionLifecycle(t *testing.T) {
	s := newSources(newApp(&review.Repo{}, false))
	c := testClient{handler: s, token: rand.Text()}
	var ids []string
	for range maxImports {
		id := c.openImport(t, "", documentManifest, "contents\n")
		c.inSource(id).imported(t, testFile, "document", 1, 0)
		ids = append(ids, id)
	}
	c.send(t, c.upload(t, documentManifest, "over capacity"), 429)
	for i, action := range []string{"replace", "close", "expire"} {
		t.Run(action, func(t *testing.T) {
			id := ids[i]
			entry := s.imports[id]
			tab := testAI{testClient: c.inSource(id), key: rand.Text()}
			_, tag := tab.list(t, "all", true)
			config := map[string]any{"mode": "all", "tag": tag, "lang": "en", "baseUrl": "http://127.0.0.1:1", "model": "local", "key": tab.key}
			session := tab.call(t, "start", config, 200).Session
			sessions := &entry.app.sessions
			live := sessions.get(session, false)
			if live == nil {
				t.Fatal("session not registered with the selected source")
			}
			sibling := testAI{testClient: c.inSource(ids[len(ids)-1]), key: tab.key}
			sibling.call(t, "forget", map[string]any{"session": session}, 410)
			tab.send(t, c.upload(t, documentManifest), 422)
			if live.ctx.Err() != nil {
				t.Fatal("failed replacement or sibling closed the active session")
			}
			switch action {
			case "replace":
				next := c.openImport(t, id, documentManifest, "replacement\n")
				if live.ctx.Err() != nil {
					t.Fatal("lost previous view before receiving replacement")
				}
				c.inSource(next).imported(t, testFile, "document", 1, 0)
			case "close":
				tab.send(t, c.request(t, "POST", "/api/close", ""), 204)
			case "expire":
				s.expire(id)
				if live.ctx.Err() != nil {
					t.Fatal("active source expired early")
				}
				s.mu.Lock()
				entry.last = time.Now().Add(-sourceLifetime)
				s.mu.Unlock()
				s.expire(id)
			}
			if live.ctx.Err() == nil || sessions.get(session, false) != nil {
				t.Fatal("closing source retained a live credential or session")
			}
			tab.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 410)
			// Simulate a request routed to the old app just before it closed.
			late := testAI{testClient: testClient{handler: entry.app.routes, token: c.token}, key: tab.key}
			late.call(t, "start", config, 410)
		})
	}
}

func TestUnclaimedImport(t *testing.T) {
	s := newSources(newApp(&review.Repo{}, false))
	c := testClient{handler: s, token: rand.Text()}
	first := c.openImport(t, "", documentManifest, "original\n")
	tab := c.inSource(first)
	tab.imported(t, testFile, "document", 1, 0)
	for range 2 * maxImports {
		c.openImport(t, first, documentManifest, "abandoned\n")
	}
	next := c.openImport(t, first, documentManifest, "replacement\n")
	s.mu.Lock()
	s.imports[next].last = time.Now().Add(-claimTimeout)
	s.mu.Unlock()
	s.expire(next)
	tab.imported(t, testFile, "document", 1, 0)
	c.inSource(next).send(t, c.request(t, "GET", "/api/files?mode=all", ""), 410)
	retry := c.openImport(t, first, documentManifest, "retry\n")
	c.inSource(retry).imported(t, testFile, "document", 1, 0)
	tab.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 410)
}

func TestImportBusyAndCancellation(t *testing.T) {
	s := newSources(newApp(&review.Repo{}, false))
	c := testClient{handler: s, token: rand.Text()}
	id := c.openImport(t, "", documentManifest, "original\n")
	tab := c.inSource(id)
	r := c.upload(t, documentManifest, "discarded")
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader, writer := io.Pipe()
	defer writer.Close()
	r.Body = reader
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer reader.Close()
		tab.handler.ServeHTTP(httptest.NewRecorder(), r.WithContext(ctx))
	}()
	// This write returns only after the first upload holds the parser slot.
	if _, err := writer.Write(body[:1]); err != nil {
		t.Fatal(err)
	}
	c.send(t, c.upload(t, documentManifest, "second"), 429)
	tab.list(t, "all", true)
	cancel()
	// Complete a valid upload so only cancellation prevents a replacement.
	if _, err := writer.Write(body[1:]); err != nil && err != io.ErrClosedPipe {
		t.Fatal(err)
	}
	writer.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("interrupted upload stayed busy")
	}
	tab.list(t, "all", true)
	if len(s.imports) != 1 {
		t.Fatal("canceled upload replaced or added a source")
	}
	c.openImport(t, id, documentManifest, "new\n")
}
