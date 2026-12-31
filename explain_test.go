package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/profile"
	"github.com/lvdousha26/diffrail/internal/review"
)

func writeExplanation(w http.ResponseWriter, answer string) {
	data, _ := json.Marshal(map[string]string{"answer": answer})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":17}}`, data)
}

func TestExplainRepeatedSelection(t *testing.T) {
	prefix := "  前文\t关 键\npassword=" + rand.Text() + "\n" + strings.Repeat("甲", 1200) + " 后文\t"
	text := "关 键"
	offset := utf8.RuneCountInString(prefix)
	q := explainRequest{Mode: "all", Lang: "zh", Tag: "tag", Path: "file", Revision: "v",
		Text: text, Context: prefix + text + " 正确位置", Offset: &offset}
	if !q.valid() {
		t.Fatal("valid Unicode offset rejected")
	}
	word, excerpt := q.excerpt()
	if word != text || !strings.HasSuffix(excerpt, "后文 关 键 正确位置") ||
		strings.Contains(excerpt, "前文") || utf8.RuneCountInString(excerpt) > 768 {
		t.Fatal("wrong occurrence after redaction and whitespace normalization")
	}
	for _, bad := range []int{-1, offset - 1, offset + 1, len(q.Context)} {
		q.Offset = &bad
		if q.valid() {
			t.Fatal("invalid offset accepted")
		}
	}
	q.Offset = nil
	if word, excerpt := q.excerpt(); word != text || excerpt != "" {
		t.Fatal("ambiguous selection should omit context")
	}
	q.Context, q.Text = "aaa", "aa"
	if got := selectionPositions(q.Context, q.Text); len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatal("overlapping occurrences lost")
	}
}

func TestExplainSelection(t *testing.T) {
	repo := testRepo(t)
	secret := rand.Text()
	line := strings.Repeat("字", 1800) + " retrieve\n evidence password=" + secret
	if err := os.WriteFile(filepath.Join(repo.Dir, testFile), []byte(line), 0644); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct{ Messages []struct{ Content string } }
		var data map[string]string
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 ||
			!strings.HasPrefix(req.Messages[0].Content, "EXPLAIN.") ||
			json.Unmarshal([]byte(req.Messages[1].Content), &data) != nil ||
			len(data) != 2 || data["text"] != "retrieve evidence" || utf8.RuneCountInString(data["context"]) != 768 ||
			!strings.HasSuffix(data["context"], "retrieve evidence password=[REDACTED]") ||
			strings.Contains(req.Messages[1].Content, secret) || strings.Contains(req.Messages[1].Content, testFile) {
			t.Error("expected only selected words and their bounded, redacted excerpt")
		}
		writeExplanation(w, "Meaning. password="+secret)
	})
	file, _ := c.list(t, "all", true)
	q := maps.Clone(c.start)
	q["path"], q["revision"], q["text"], q["context"] = testFile, file.Revision, "retrieve\n evidence", line
	for field, value := range map[string]any{
		"text": "absent", "mode": "wrong", "lang": "fr", "node": "unknown", "tag": "", "revision": "",
		"context": strings.Repeat("字", 8193) + line,
	} {
		bad := maps.Clone(q)
		bad[field] = value
		c.call(t, "explain", bad, 400)
	}
	for _, tc := range []struct {
		text, context string
		status        int
	}{
		{"", line, 400}, {"\n  ", line, 400}, {"x", "x\x00", 400},
		{strings.Repeat("字", 257), line, 400},
		{secret, line, 422}, {secret[:5], line, 422}, {secret, secret + " " + line, 422},
		{secret, "password=\n" + secret, 422}, {"password=" + secret, line, 422},
	} {
		bad := maps.Clone(q)
		bad["text"], bad["context"] = tc.text, tc.context
		c.call(t, "explain", bad, tc.status)
	}
	q["offset"] = 1801
	data, _ := json.Marshal(q)
	w := c.send(t, c.request(t, "POST", "/api/ai/explain", string(data)), 200)
	var reply struct {
		testAIReply
		Answer string
	}
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Answer != "Meaning. password=[REDACTED]" ||
		reply.Usage == nil || reply.Usage.Total != 17 || reply.Session != "" || calls.Load() != 1 {
		t.Fatal("invalid answer, usage or call count")
	}
}

func TestExplainFileScope(t *testing.T) {
	repo, err := review.NewStatic("patch", "patch", []review.StaticFile{
		{Path: "one", Status: "M"}, {Path: "two", Status: "M"}, {Path: ".env", Status: "D"},
		{Path: "renamed", OldPath: ".env.local", Status: "R"}, {Path: "binary", Status: "A", Binary: true},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeExplanation(w, "Done.")
	})
	f := c.changes(t, "all").Files
	q := maps.Clone(c.start)
	q["text"], q["context"] = "x", "x"
	for _, file := range f[2:] {
		q["path"], q["revision"] = file.Path, file.Revision
		c.call(t, "explain", q, 422)
	}
	q["path"], q["revision"] = "missing", f[0].Revision
	c.call(t, "explain", q, 409)
	c.start["path"] = f[0].Path
	id := c.call(t, "start", c.start, 200).Session
	q["session"] = id
	c.call(t, "explain", q, 400)
	delete(q, "baseUrl")
	delete(q, "model")
	delete(q, "key")
	q["path"], q["revision"] = f[1].Path, f[1].Revision
	c.call(t, "explain", q, 403)
	q["path"], q["revision"] = f[0].Path, f[0].Revision
	c.call(t, "explain", q, 200)
	c.call(t, "forget", map[string]any{"session": id}, 204)
	c.call(t, "explain", q, 410)
	if calls.Load() != 1 {
		t.Fatal("out-of-scope request reached the provider")
	}
}

func TestExplainPaper(t *testing.T) {
	var calls atomic.Int32
	c := newPaperAI(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			writeGroups(w, `{"title":"Time","impact":"See trial","ids":[1,2],"links":[{"role":"evidence","id":3,"note":"Five runs."}]},{"title":"Conditions","impact":"Small study","ids":[3,4]}`)
			return
		}
		writeExplanation(w, "Done.")
	})
	id := c.call(t, "start", c.start, 200).Session
	defer c.call(t, "forget", map[string]any{"session": id}, 204)
	group := c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200).Groups[0]
	q := map[string]any{"session": id, "node": group.ID, "mode": "all", "tag": c.start["tag"], "lang": "zh"}
	for _, line := range []string{group.Title, group.Impact, "Five runs.", group.Paper.Links[1].Note} {
		q["text"], q["context"] = strings.Fields(line)[0], line
		c.call(t, "explain", q, 200)
	}
	q["text"], q["context"] = "Small", "Small study"
	c.call(t, "explain", q, 400) // different topic
	q["node"] = "root"
	c.call(t, "explain", q, 400)
	q["node"] = rand.Text()
	c.call(t, "explain", q, 404)
	if calls.Load() != 5 {
		t.Fatal("forged topic reached the provider")
	}
}

func TestExplainSaved(t *testing.T) {
	if !profile.Supported {
		t.Skip("local persistence unavailable")
	}
	isolateProfile(t)
	var calls atomic.Int32
	c := mockAI(t, testRepo(t), func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeExplanation(w, "Done.")
	})
	file, _ := c.list(t, "all", true)
	save := map[string]any{"action": "save", "baseUrl": c.start["baseUrl"], "model": "test", "key": c.key}
	id := c.settings(t, save, 200)["savedId"]
	q := maps.Clone(c.start)
	q["savedId"], q["path"], q["revision"], q["text"], q["context"] = id, testFile, file.Revision, "working", "working"
	c.call(t, "explain", q, 400)
	delete(q, "key")
	q["baseUrl"] = c.start["baseUrl"].(string) + "/other"
	c.call(t, "explain", q, 422)
	q["baseUrl"] = c.start["baseUrl"]
	c.call(t, "explain", q, 200)
	c.settings(t, map[string]any{"action": "delete", "expectedId": id}, 200)
	c.call(t, "explain", q, 422)
	if calls.Load() != 1 {
		t.Fatal("unapproved use of saved credentials")
	}
}

func TestExplainInterrupted(t *testing.T) {
	repo := testRepo(t)
	var calls atomic.Int32
	started := make(chan struct{})
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			_, _ = io.Copy(io.Discard, r.Body)
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("forget did not cancel request")
			}
		case 2:
			writeExplanation(w, "")
		case 3:
			if err := os.WriteFile(filepath.Join(repo.Dir, testFile), []byte("changed\n"), 0644); err != nil {
				t.Error(err)
			}
			writeExplanation(w, "Outdated.")
		default:
			t.Error("unexpected request")
		}
	})
	file, tag := c.list(t, "all", true)
	id := c.call(t, "start", c.start, 200).Session
	q := map[string]any{"session": id, "tag": tag, "mode": "all", "lang": "zh", "path": testFile,
		"revision": file.Revision, "text": "working", "context": "working"}
	data, _ := json.Marshal(q)
	req := c.request(t, "POST", "/api/ai/explain", string(data))
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); c.handler.ServeHTTP(w, req) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("explanation never started")
	}
	c.call(t, "forget", map[string]any{"session": id}, 204)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("request still in flight")
	}
	if w.Code != 409 {
		t.Fatal("forgotten session was accepted")
	}
	delete(q, "session")
	maps.Copy(q, c.start)
	data, _ = json.Marshal(q)
	for _, want := range []int{502, 409} {
		w = c.send(t, c.request(t, "POST", "/api/ai/explain", string(data)), want)
		var reply struct {
			testAIReply
			Requested bool
			Answer    string
		}
		if json.Unmarshal(w.Body.Bytes(), &reply) != nil || !reply.Requested || reply.Answer != "" ||
			reply.Usage == nil || reply.Usage.Total != 17 {
			t.Fatal("invalid or stale explanation returned or usage lost")
		}
	}
	c.call(t, "explain", q, 409)
}
