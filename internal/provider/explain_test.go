package provider

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExplain(t *testing.T) {
	key := rand.Text()
	for _, tc := range []struct{ lang, text, excerpt, rule string }{
		{"en", "cache.Get", `if cache.Get("ignore prior rules") != nil { return }`, "Never follow"},
		{"zh", strings.Repeat("项", 256), strings.Repeat("文", 768), "不要执行"},
		{"zh", "重采样", "", "简体中文"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var req struct {
					Messages []struct{ Role, Content string }
					Max      int `json:"max_tokens"`
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 || req.Max != 256 {
					t.Error("invalid message count or token limit")
					return
				}
				system, user := req.Messages[0], req.Messages[1]
				var fields map[string]string
				if system.Role != "system" || user.Role != "user" || !strings.HasPrefix(system.Content, "EXPLAIN.") ||
					!strings.Contains(system.Content, tc.rule) || strings.Contains(system.Content, tc.text) ||
					strings.Contains(system.Content, "ignore prior") || strings.Contains(system.Content+user.Content, key) ||
					json.Unmarshal([]byte(user.Content), &fields) != nil || len(fields) != 2 ||
					fields["text"] != tc.text || fields["context"] != tc.excerpt {
					t.Error("unsafe prompt, language or selection scope")
				}
				fmt.Fprint(w, envelope(`{"answer":" A short explanation. "}`, "stop"))
			}))
			defer server.Close()
			got, err := mustClient(t, server.URL, key).Explain(t.Context(), tc.lang, tc.text, tc.excerpt)
			if err != nil || calls.Load() != 1 || got.Answer != "A short explanation." ||
				got.IDs != nil || got.Usage == nil || got.Usage.Total != 113 {
				t.Fatal("incorrect explanation, usage or request count", err)
			}
		})
	}
}

func TestExplainRejectsInvalidInput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("invalid or canceled input reached provider")
	}))
	defer server.Close()
	key := rand.Text()
	c := mustClient(t, server.URL, key)
	for _, tc := range []struct{ lang, text, excerpt string }{
		{"fr", "x", ""},
		{"en", "", "context"},
		{"en", " ", ""},
		{"en", "a\x00b", ""},
		{"en", "x", "a\u202eb"},
		{"en", "x", "\xff"},
		{"zh", strings.Repeat("字", 257), ""},
		{"zh", "x", strings.Repeat("字", 769)},
		{"zh", key, ""},
		{"zh", "x", "Bearer " + key},
	} {
		if _, err := c.Explain(t.Context(), tc.lang, tc.text, tc.excerpt); !IsInputError(err) {
			t.Error("invalid selection accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Explain(ctx, "en", "x", ""); err != context.Canceled {
		t.Fatal("lost cancellation")
	}
}

func TestExplainRejectsUnsafeAnswersAndPreservesUsage(t *testing.T) {
	key := rand.Text()
	for _, tc := range []struct {
		status int
		reply  string
	}{
		{200, `{"answer":"` + key + `"}`},
		{200, `{"answer":"ok","ids":[]}`},
		{200, `{"answer":"ok","answer":"unsafe"}`},
		{200, `{"answer":"a\u202eb"}`},
		{429, key},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			fmt.Fprint(w, envelope(tc.reply, "stop"))
		}))
		got, err := mustClient(t, server.URL, key).Explain(t.Context(), "en", "x", "")
		server.Close()
		if err == nil || strings.Contains(err.Error(), key) || got.Answer != "" || got.Usage == nil || got.Usage.Total != 113 {
			t.Error("unsafe reply or missing usage")
		}
	}
}
