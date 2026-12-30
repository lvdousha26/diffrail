package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/provider"
)

func TestAskTopic(t *testing.T) {
	t.Run("quick", func(t *testing.T) { checkAskTopic(t, false) })
	t.Run("full", func(t *testing.T) { checkAskTopic(t, true) })
}

func checkAskTopic(t *testing.T, full bool) {
	repo := testRepo(t)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo.Dir, testFile), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	// A file-level permission check alone would leak the sibling hunk.
	secret := rand.Text()
	write("old_first\nunchanged\nold_second\n")
	runGit(t, repo.Dir, "--literal-pathspecs", "add", testFile)
	runGit(t, repo.Dir, "-c", "user.name=Diffrail", "-c", "user.email=test@example.invalid", "commit", "-qm", "two hunks")
	write("new_first password=" + secret + "\nunchanged\nnew_second\n")

	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
			t.Error("invalid model request")
			return
		}
		data := req.Messages[1].Content
		if strings.Contains(data, secret) {
			t.Error("credential sent in model input")
		}
		if !strings.HasPrefix(req.Messages[0].Content, "ASK.") {
			writeGroups(w, `{"title":"First","impact":"One","ids":[1]},{"title":"Second","impact":"Two","ids":[2]}`)
			return
		}
		var q provider.Question
		if err := json.Unmarshal([]byte(data), &q); err != nil || len(q.Items) != 1 {
			t.Error("expected a question with a single scoped excerpt")
			return
		}
		n := calls.Add(1)
		title, impact, want, other := "First", "One", "new_first", "new_second"
		var prev, answer string
		switch n {
		case 1:
			if !strings.Contains(q.Question, "[REDACTED]") || !strings.Contains(q.Items[0].Evidence, "[REDACTED]") {
				t.Error("question or code not redacted")
			}
		case 2:
			title, impact, want, other = "Second", "Two", other, want
		case 3:
			prev, answer = "Why password=[REDACTED]", "Answer 1"
		case 4:
			prev, answer = "When?", "Answer 3"
			if strings.Contains(data, "Answer 1") {
				t.Error("more than one previous turn included")
			}
		default:
			t.Error("unexpected model call")
		}
		if q.PreviousQuestion != prev || q.PreviousAnswer != answer || q.Title != title || q.Impact != impact ||
			!strings.Contains(q.Items[0].Evidence, want) || strings.Contains(data, other) {
			t.Error("wrong topic, scope or previous turn")
		}
		writeTestAnswer(w, int(n), 1)
	})
	c.start["full"], c.start["path"] = full, testFile
	id := c.call(t, "start", c.start, 200).Session
	var groups []topic
	if full {
		p := c.plan(t, id)
		groups = c.step(t, id, p.Cursor, p.Estimate).Groups
	} else {
		groups = c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200).Groups
	}
	if len(groups) != 2 {
		t.Fatalf("expected two independent topics, got %d", len(groups))
	}
	ask := func(index int, text string, n int, cached bool) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"session": id, "node": groups[index].ID, "question": text})
		if err != nil {
			t.Fatal(err)
		}
		w := c.send(t, c.request(t, "POST", "/api/ai/ask", string(body)), 200)
		var got struct {
			testAIReply
			Answer  string
			Refs    []reference
			Partial bool
		}
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Answer != fmt.Sprintf("Answer %d", n) || !got.Partial || len(got.Refs) != 1 ||
			strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "new_") {
			t.Fatal("bad answer or raw evidence returned")
		}
		if got.Cached != cached || cached != (got.Usage == nil) || !cached && got.Usage.Total != 17 {
			t.Fatal("missing or duplicate question usage")
		}
		ref := got.Refs[0]
		if ref.Path != testFile || ref.File != 0 || ref.Page != 0 || max(ref.Old, ref.New) != 1+2*index {
			t.Fatalf("citation outside its hunk: %+v", ref)
		}
	}
	question := "Why password=" + secret
	now := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(filepath.Join(repo.Dir, testFile), now, now); err != nil {
		t.Fatal(err)
	}
	ask(0, question, 1, false)
	ask(1, question, 2, false)
	ask(0, "When?", 3, false)
	ask(0, "Where?", 4, false)
	ask(0, question, 1, true)
	query := map[string]any{"session": id, "node": groups[0].ID, "question": question}
	write("edited during review\n")
	// Replay before the browser's next file-list poll.
	c.call(t, "ask", query, 409)
	c.call(t, "forget", map[string]any{"session": id}, 204)
	c.call(t, "ask", query, 410)
	if calls.Load() != 4 {
		t.Fatal("cached or stale question reached the provider")
	}
}

func writeTestAnswer(w http.ResponseWriter, number, ref int) {
	data := fmt.Sprintf(`{"answer":"Answer %d","ids":[%d]}`, number, ref)
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":17}}`, data)
}

func TestAskGuards(t *testing.T) {
	repo := testRepo(t)
	started := make(chan struct{})
	gate, release := context.WithCancel(t.Context())
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			writeGroups(w, `{"title":"Update","impact":"Replaces text","ids":[1]}`)
		case 2:
			writeTestAnswer(w, 1, 99)
		case 3:
			close(started)
			<-gate.Done()
			writeTestAnswer(w, 2, 1)
		default:
			t.Error("unexpected charge")
		}
	})
	defer release()
	id := c.call(t, "start", c.start, 200).Session
	defer c.call(t, "forget", map[string]any{"session": id}, 204)
	node := c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200).Groups[0].ID
	q := map[string]any{"session": id, "node": node, "question": "why?", "path": testFile}
	c.call(t, "ask", q, 400)
	delete(q, "path")
	for _, invalid := range []string{"  ", strings.Repeat("字", 501)} {
		q["question"] = invalid
		c.call(t, "ask", q, 400)
	}
	q["question"] = strings.Repeat("字", 500)
	q["node"] = "root"
	c.call(t, "ask", q, 400)
	q["node"] = rand.Text()
	c.call(t, "ask", q, 404)
	q["node"] = node
	if got := c.call(t, "ask", q, 502); got.Usage == nil || got.Usage.Total != 17 {
		t.Fatal("invalid provider citation lost the charge")
	}

	// An invalid answer isn't cached. Hold the retry open while another
	// click arrives, then change the snapshot before the response returns.
	body, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	req := c.request(t, "POST", "/api/ai/ask", string(body))
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.handler.ServeHTTP(w, req)
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("retry never reached provider")
	case <-time.After(5 * time.Second):
		t.Fatal("retry timed out")
	}
	c.call(t, "ask", q, 429)
	if err := os.WriteFile(filepath.Join(repo.Dir, testFile), []byte("new revision\n"), 0644); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("retry did not finish")
	}
	var result testAIReply
	if w.Code != 409 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Usage == nil || result.Usage.Total != 17 ||
		strings.Contains(w.Body.String(), "Answer 2") || calls.Load() != 3 {
		t.Fatal("stale answer returned or usage lost")
	}
}
