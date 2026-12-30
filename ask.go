package main

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

type reference struct {
	Path string `json:"path"`
	Old  int    `json:"old"`
	New  int    `json:"new"`
	File int    `json:"file"`
	Page int    `json:"page"`
}

type exchange struct {
	node, question string
	Answer         string      `json:"answer"`
	Refs           []reference `json:"refs"`
}

// Never store excerpts, credentials or conversations in the topic cache.
// One outstanding question per session keeps the previous turn unambiguous.
type questionHistory struct {
	mu    sync.Mutex
	turns []exchange
}

func (v *view) questionSources(node *summaryNode, scope outline.Scope) ([]outline.Scope, error) {
	if len(node.sources) == 0 {
		return []outline.Scope{scope}, nil
	}
	// Full topics can contain disjoint spans. Refresh only file handles,
	// never replace these scopes with a whole-file permission.
	v.mu.Lock()
	defer v.mu.Unlock()
	sources := slices.Clone(node.sources)
	for i, source := range sources {
		files, ok := v.liveFiles(source.Files)
		if !ok {
			return nil, review.ErrStale
		}
		sources[i].Files = files
	}
	return sources, nil
}

func redactedLine(text string, limit int) string {
	line := outline.Redact(text)
	if utf8.RuneCountInString(line) > limit {
		return string([]rune(line)[:limit-1]) + "…"
	}
	return line
}

func (a *app) ask(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Session  string `json:"session"`
		Node     string `json:"node"`
		Question string `json:"question"`
	}
	if !decodeRequest(w, r, 8<<10, &q) {
		return
	}
	text := strings.TrimSpace(q.Question)
	if q.Session == "" || q.Node == "" || q.Node == "root" || text == "" || utf8.RuneCountInString(text) > 500 {
		fail(w, http.StatusBadRequest, "invalid topic question")
		return
	}
	text = strings.Join(strings.Fields(outline.Redact(text)), " ")
	if strings.IndexFunc(text, unicode.IsControl) >= 0 || utf8.RuneCountInString(text) > 500 {
		fail(w, http.StatusBadRequest, "invalid topic question")
		return
	}
	s := a.sessions.get(q.Session, false)
	if s == nil {
		fail(w, http.StatusGone, "AI session expired")
		return
	}
	s.mu.Lock()
	node := s.nodes[q.Node]
	s.mu.Unlock()
	if node == nil {
		fail(w, http.StatusNotFound, "unknown summary")
		return
	}
	h := &s.questions
	if !h.mu.TryLock() {
		fail(w, http.StatusTooManyRequests, "question in progress")
		return
	}
	defer h.mu.Unlock()
	ctx, cancel := s.requestContext(r)
	defer cancel()
	v, scope := a.views[s.mode], node.scope
	// Auto-refresh may be paused. Check Git before spending, before
	// serving cached answers and after a potentially slow model response.
	current := func() bool {
		if a.repo.Kind == "" {
			if _, _, err := v.refresh(ctx, a, s.mode, false); err != nil {
				return false
			}
		}
		return ctx.Err() == nil && s.ctx.Err() == nil && v.matchBranch(s, node, &scope)
	}
	if !current() {
		summaryError(w, review.ErrStale)
		return
	}
	input := provider.Question{Title: redactedLine(node.title, 96), Impact: redactedLine(node.impact, 220), Question: text}
	for i := len(h.turns) - 1; i >= 0; i-- {
		turn := h.turns[i]
		if turn.node != q.Node {
			continue
		}
		if turn.question == text {
			// Make a revisited answer the context for the next follow-up.
			copy(h.turns[i:], h.turns[i+1:])
			h.turns[len(h.turns)-1] = turn
			sendJSON(w, http.StatusOK, map[string]any{"answer": turn.Answer, "refs": turn.Refs, "partial": true, "cached": true})
			return
		}
		if input.PreviousQuestion == "" {
			input.PreviousQuestion, input.PreviousAnswer = turn.question, turn.Answer
		}
	}

	sources, err := v.questionSources(node, scope)
	if err != nil {
		summaryError(w, err)
		return
	}
	evidence, err := outline.QuestionEvidence(ctx, a.repo, s.mode, sources, text)
	if err != nil {
		summaryError(w, err)
		return
	}
	if !v.matchBranch(s, node, &scope) || ctx.Err() != nil {
		summaryError(w, review.ErrStale)
		return
	}
	for _, e := range evidence {
		input.Items = append(input.Items, e.Item)
	}
	result, err := s.client.Ask(ctx, s.lang, input)
	if provider.IsInputError(err) {
		fail(w, http.StatusBadRequest, "invalid topic question")
		return
	}
	if !current() {
		sendJSON(w, http.StatusConflict, map[string]any{"error": review.ErrStale.Error(), "usage": result.Usage, "requested": true})
		return
	}
	if err != nil {
		sendJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "usage": result.Usage, "requested": true})
		return
	}
	turn := exchange{node: q.Node, question: text, Answer: redactedLine(result.Answer, 800), Refs: make([]reference, 0, len(result.IDs))}
	for _, id := range result.IDs {
		e := evidence[id-1] // The provider validates IDs against this exact list.
		turn.Refs = append(turn.Refs, reference{e.Path, e.Old, e.New, e.File, e.Page})
	}
	if len(h.turns) == 64 {
		h.turns = h.turns[1:]
	}
	h.turns = append(h.turns, turn)
	sendJSON(w, http.StatusOK, map[string]any{"answer": turn.Answer, "refs": turn.Refs, "partial": true, "cached": false, "usage": result.Usage})
}
