package main

import (
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// One explicit crop at a time. Never keep images or captions in a session.
type figureHistory struct {
	mu      sync.Mutex
	answers []figureRecord
}

type figureRecord struct{ key, answer string }

func (h *figureHistory) remember(key, answer string) {
	if len(h.answers) == 64 {
		h.answers = h.answers[1:]
	}
	h.answers = append(h.answers, figureRecord{key, answer})
}

func (a *app) readFigure(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Session string `json:"session"`
		Model   string `json:"model"`
		Image   string `json:"image"`
		Context string `json:"context"`
	}
	if !decodeRequest(w, r, provider.MaxFigureRequestBytes, &q) {
		return
	}
	if q.Session == "" || q.Image == "" || utf8.RuneCountInString(q.Context) > provider.MaxFigureContext {
		fail(w, http.StatusBadRequest, "invalid figure request")
		return
	}
	s := a.sessions.get(q.Session, false)
	if s == nil {
		fail(w, http.StatusGone, "AI session expired")
		return
	}
	// Only a snapshot with an actual, single PDF has physical pages.
	if !s.paper || a.repo.PDFPageForLine(1) == 0 {
		fail(w, http.StatusUnprocessableEntity, "figure reading requires a PDF paper")
		return
	}
	h := &s.figures
	if !h.mu.TryLock() {
		fail(w, http.StatusTooManyRequests, "figure reading in progress")
		return
	}
	defer h.mu.Unlock()
	ctx, cancel := s.requestContext(r)
	defer cancel()
	caption := strings.Join(strings.Fields(outline.Redact(q.Context)), " ")
	crop, err := s.client.PrepareFigure(s.lang, q.Model, q.Image, caption)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid figure request")
		return
	}
	key := crop.Key()
	var answer string
	for _, record := range h.answers {
		if record.key == key {
			answer = record.answer
			break
		}
	}
	if answer == "" {
		if data := s.disk.load(key, 4096); data != nil && s.client.ValidFigureAnswer(string(data)) {
			answer = string(data)
			h.remember(key, answer)
		}
	}
	current := func() bool {
		return ctx.Err() == nil && s.ctx.Err() == nil && a.views[s.mode].matches(s, nil)
	}
	if !current() {
		summaryError(w, review.ErrStale)
		return
	}
	if answer != "" {
		sendJSON(w, http.StatusOK, map[string]any{"answer": answer, "cached": true, "cacheWarning": s.cacheWarning()})
		return
	}
	result, err := crop.Read(ctx)
	if !current() {
		sendJSON(w, http.StatusConflict, map[string]any{"error": review.ErrStale.Error(), "usage": result.Usage, "requested": true})
		return
	}
	if err != nil {
		sendJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "usage": result.Usage, "requested": true})
		return
	}
	answer = redactedLine(result.Answer, 800)
	h.remember(key, answer)
	s.disk.save(ctx, key, []byte(answer))
	sendJSON(w, http.StatusOK, map[string]any{
		"answer": answer, "cached": false, "usage": result.Usage, "cacheWarning": s.cacheWarning(),
	})
}
