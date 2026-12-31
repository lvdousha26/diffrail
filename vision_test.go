package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/review"
	"github.com/lvdousha26/diffrail/internal/testdocs"
)

func figureFixture(t *testing.T, pdf bool) (*review.Repo, string) {
	t.Helper()
	f := review.StaticFile{Path: "paper.md", Added: 1, Changes: []review.Change{{New: 1, Text: "private source"}}}
	if pdf {
		f.Path, f.PDF = "paper.pdf", testdocs.PDF("private source", "appendix")
	}
	repo, err := review.NewStatic(f.Path, "document", []review.StaticFile{f}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 10, 12))); err != nil {
		t.Fatal(err)
	}
	return repo, "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestFigureSessionCache(t *testing.T) {
	cache := tempCache(t)
	repo, crop := figureFixture(t, true)
	secret := rand.Text()
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(b, []byte(secret)) || bytes.Contains(b, []byte("private source")) ||
			!bytes.Contains(b, []byte("Figure 1 password=[REDACTED]")) || !bytes.Contains(b, []byte("data:image/png;base64,")) ||
			!bytes.Contains(b, []byte(`"model":"visual"`)) {
			t.Error("missing crop, caption or selected model, or secret leaked")
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":87}}`, `{"answer":"Average falls by 3%."}`)
	})
	c.start["paper"] = true
	c.start["persist"] = true
	q := map[string]any{"model": "visual", "image": crop, "context": "Figure 1\npassword=" + secret}
	for i := range 2 {
		s := c.call(t, "start", c.start, 200).Session
		q["session"] = s
		if i == 0 && calls.Load() != 0 {
			t.Fatal("started reading a figure without consent")
		}
		for j := range 2 {
			reply := c.call(t, "figure", q, 200)
			cached := i+j > 0
			if reply.Cached != cached || cached != (reply.Usage == nil) || !cached && reply.Usage.Total != 87 || calls.Load() != 1 {
				t.Fatalf("session %d attempt %d: cache=%t, usage=%+v, calls=%d", i, j, reply.Cached, reply.Usage, calls.Load())
			}
		}
		c.call(t, "forget", map[string]any{"session": s}, 204)
		c.call(t, "figure", q, 410)
	}
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 {
		t.Fatal("expected one isolated cache entry", err)
	}
	b, err := os.ReadFile(filepath.Join(cache, entries[0].Name()))
	if err != nil || !bytes.Contains(b, []byte("Average falls")) {
		t.Fatal("missing figure interpretation")
	}
	for _, raw := range []string{"Figure 1", secret, c.key, "paper.pdf", "visual", "private source", "data:image/", "iVBORw0KGgo"} {
		if bytes.Contains(b, []byte(raw)) {
			t.Fatal("cache retained raw inputs")
		}
	}
}

func TestFigureRequiresPaperPDF(t *testing.T) {
	for _, pdf := range []bool{false, true} {
		repo, crop := figureFixture(t, pdf)
		c := mockAI(t, repo, func(http.ResponseWriter, *http.Request) { t.Error("unexpected model request") })
		c.start["paper"] = !pdf
		s := c.call(t, "start", c.start, 200).Session
		c.call(t, "figure", map[string]any{"session": s, "image": crop}, 422)
		c.call(t, "forget", map[string]any{"session": s}, 204)
	}
}

func TestFigureCancellation(t *testing.T) {
	repo, crop := figureFixture(t, true)
	started := make(chan struct{})
	gate, release := context.WithCancel(t.Context())
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) != 1 {
			t.Error("duplicate request")
			return
		}
		close(started)
		<-gate.Done()
	})
	defer release()
	c.start["paper"] = true
	s := c.call(t, "start", c.start, 200).Session
	q := map[string]any{"session": s, "image": crop, "context": strings.Repeat("文", 601)}
	c.call(t, "figure", q, 400)
	delete(q, "context")
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	req := c.request(t, "POST", "/api/ai/figure", string(b))
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); c.handler.ServeHTTP(w, req) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("reader never started")
	}
	c.call(t, "figure", q, 429)
	c.call(t, "forget", map[string]any{"session": s}, 204)
	select {
	case <-done:
		if w.Code != http.StatusConflict || calls.Load() != 1 {
			t.Fatal("expired session received a response")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("forget did not cancel figure request")
	}
}
