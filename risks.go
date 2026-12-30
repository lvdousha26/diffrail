package main

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/lvdousha26/diffrail/internal/full"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/review"
)

type riskScan struct {
	mu               sync.Mutex
	list             outline.RiskList
	scanned, skipped int
	done             bool
	pages            map[int][]riskLink
	// Protected by summarySession.mu. Source-only handles cannot be
	// expanded, queried or counted against the topic budget.
	nodes map[string]*summaryNode
}

type riskLink struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	reference
}

func (r *riskScan) complete(list outline.RiskList, scanned, skipped int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list, r.scanned, r.skipped, r.done = list, scanned, skipped, true
}

// Quick topics only see samples. Independently check every authorized file
// locally, yielding between files so a paused scan can resume at its cursor.
func (r *riskScan) advance(ctx context.Context, repo *review.Repo, s *summarySession, files []review.File) error {
	if r.scanned == 0 {
		r.skipped = s.skipped
	}
	start := time.Now()
	for r.scanned < len(files) {
		next := r.list
		err := outline.WalkBlocks(ctx, repo, s.mode, files[r.scanned], func(b outline.Block) error {
			next.Add(b)
			return ctx.Err()
		})
		switch {
		case errors.Is(err, review.ErrNotText):
			r.skipped++
		case err != nil:
			return err
		default:
			r.list = next
		}
		r.scanned++
		if time.Since(start) >= 400*time.Millisecond {
			break
		}
	}
	r.done = r.scanned == len(files)
	return nil
}

const riskPageSize = 12

func (s *summarySession) riskPage(page int) []riskLink {
	r := &s.risks
	if links, ok := r.pages[page]; ok {
		return links
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.nodes == nil {
		r.nodes = make(map[string]*summaryNode)
		r.pages = make(map[int][]riskLink)
	}
	links := make([]riskLink, 0, riskPageSize)
	start := page * riskPageSize
	for _, item := range r.list.Items[start:min(start+riskPageSize, len(r.list.Items))] {
		id := rand.Text()
		r.nodes[id] = &summaryNode{scope: item.Scope}
		links = append(links, riskLink{id, item.Kind, reference{Path: item.Path, Old: item.Old, New: item.New}})
	}
	r.pages[page] = links
	return links
}

func (a *app) risks(w http.ResponseWriter, req *http.Request) {
	var q struct {
		Session string `json:"session"`
		Page    int    `json:"page"`
	}
	if !decodeRequest(w, req, 1024, &q) {
		return
	}
	if q.Session == "" || q.Page < 0 {
		summaryError(w, outline.ErrPage)
		return
	}
	s := a.sessions.get(q.Session, false)
	if s == nil {
		fail(w, http.StatusGone, "AI session expired")
		return
	}
	ctx, cancel := s.requestContext(req)
	defer cancel()
	v, r := a.views[s.mode], &s.risks
	r.mu.Lock()
	defer r.mu.Unlock()
	scope := s.root.scope
	if !v.matches(s, &scope) {
		summaryError(w, review.ErrStale)
		return
	}
	if !r.done {
		if s.fullReview {
			summaryError(w, full.ErrNotReady)
			return
		}
		if q.Page != 0 {
			summaryError(w, outline.ErrPage)
			return
		}
		if err := r.advance(ctx, a.repo, s, scope.Files); err != nil {
			summaryError(w, err)
			return
		}
		if !v.matches(s, nil) || ctx.Err() != nil {
			summaryError(w, review.ErrStale)
			return
		}
		if !r.done {
			sendJSON(w, http.StatusOK, map[string]any{"done": false, "scanned": r.scanned, "files": len(scope.Files)})
			return
		}
	}
	count := len(r.list.Items)
	pages := max(1, (count+riskPageSize-1)/riskPageSize)
	if q.Page >= pages {
		summaryError(w, outline.ErrPage)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{
		"done": true, "scanned": r.scanned, "skipped": r.skipped, "page": q.Page, "pages": pages,
		"total": r.list.Total, "retained": count, "items": s.riskPage(q.Page),
	})
}
