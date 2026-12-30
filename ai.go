package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Each tab has a separate short-lived credential and tree. A session is
// pinned to a single provider, comparison and set of allowed paths.
type summarySessions struct {
	mu      sync.Mutex
	entries map[string]*summarySession
}

type summarySession struct {
	client          *provider.Client
	mode, tag, lang string
	path, revision  string
	ctx             context.Context
	cancel          context.CancelFunc
	expiry          *time.Timer
	lastUse         time.Time

	mu    sync.Mutex
	nodes map[string]*summaryNode
}

type summaryNode struct {
	scope      outline.Scope
	expandable bool
	busy       bool
	groups     []topic
}

type topic struct {
	outline.Detail
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Impact string   `json:"impact"`
	Paths  []string `json:"paths,omitempty"`
}

const sessionLifetime = 30 * time.Minute

func (ss *summarySessions) remove(id string) {
	if s := ss.entries[id]; s != nil {
		s.expiry.Stop()
		s.cancel()
		delete(ss.entries, id)
	}
}

func (ss *summarySessions) expire(id string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if s := ss.entries[id]; s != nil {
		if remaining := sessionLifetime - time.Since(s.lastUse); remaining > 0 {
			s.expiry.Reset(remaining)
			return
		}
		ss.remove(id)
	}
}

func (ss *summarySessions) get(id string, forget bool) *summarySession {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s := ss.entries[id]
	if s != nil {
		if forget {
			ss.remove(id)
		} else {
			s.lastUse = time.Now()
		}
	}
	return s
}

type summaryConfig struct {
	Session string `json:"session"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	Key     string `json:"key"`
	Mode    string `json:"mode"`
	Tag     string `json:"tag"`
	Path    string `json:"path"`
	Lang    string `json:"lang"`
}

// startSummary only authorizes a scope. No model request is made here.
func (a *app) startSummary(w http.ResponseWriter, r *http.Request) {
	var q summaryConfig
	if !decodeRequest(w, r, 64<<10, &q) {
		return
	}
	v := a.views[q.Mode]
	if v == nil || (q.Lang != "zh" && q.Lang != "en") || q.Tag == "" ||
		(q.Session != "" && (q.BaseURL != "" || q.Model != "" || q.Key != "")) {
		fail(w, http.StatusBadRequest, "invalid AI settings")
		return
	}
	v.mu.Lock()
	files, tag := v.files, v.tag
	v.mu.Unlock()
	if _, ok := files[q.Path]; q.Tag != tag || q.Path != "" && !ok {
		fail(w, http.StatusConflict, review.ErrStale.Error())
		return
	}
	var scope outline.Scope
	skipped := 0
	for _, f := range files {
		if q.Path != "" && f.Path != q.Path {
			continue
		}
		if !f.CanSummarize() || outline.SensitivePath(f.Path) || outline.SensitivePath(f.OldPath) {
			skipped++
			continue
		}
		scope.Files = append(scope.Files, f)
	}
	if len(scope.Files) == 0 {
		fail(w, http.StatusUnprocessableEntity, outline.ErrEmpty.Error())
		return
	}
	slices.SortFunc(scope.Files, func(a, b review.File) int { return cmp.Compare(a.Path, b.Path) })

	ss := &a.sessions
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s := &summarySession{mode: q.Mode, tag: q.Tag, lang: q.Lang, lastUse: time.Now(),
		path: q.Path, revision: files[q.Path].Revision}
	if q.Session != "" {
		previous := ss.entries[q.Session]
		if previous == nil {
			fail(w, http.StatusGone, "AI session expired")
			return
		}
		s.client = previous.client
		ss.remove(q.Session)
	} else {
		client, err := provider.New(q.BaseURL, q.Model, q.Key)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.client = client
	}
	if len(ss.entries) >= 8 {
		fail(w, http.StatusTooManyRequests, "too many AI sessions")
		return
	}
	if ss.entries == nil {
		ss.entries = make(map[string]*summarySession)
	}
	id := rand.Text()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.nodes = map[string]*summaryNode{"root": {scope: scope, expandable: true}}
	s.expiry = time.AfterFunc(sessionLifetime, func() { ss.expire(id) })
	ss.entries[id] = s
	sendJSON(w, http.StatusOK, map[string]any{"session": id, "files": len(scope.Files), "skipped": skipped})
}

type summaryQuery struct {
	Session string `json:"session"`
	Node    string `json:"node"`
	File    int    `json:"file"`
	Page    int    `json:"page"`
}

// A writer touching another file must not cancel an in-flight single-file
// summary. Refresh the file handle as well, in case only its mtime changed.
func (v *view) matches(s *summarySession, scope *outline.Scope) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if s.path == "" {
		return s.tag == v.tag
	}
	f, ok := v.files[s.path]
	if !ok || f.Revision != s.revision {
		return false
	}
	if scope != nil {
		scope.Files = []review.File{f}
	}
	return true
}

func (a *app) summary(w http.ResponseWriter, r *http.Request) {
	var q summaryQuery
	if !decodeRequest(w, r, 1024, &q) {
		return
	}
	forget := r.URL.Path == "/api/ai/forget"
	source := r.URL.Path == "/api/ai/source"
	if q.Session == "" || (!forget && q.Node == "") || (!source && (q.File != 0 || q.Page != 0)) {
		fail(w, http.StatusBadRequest, "invalid summary request")
		return
	}
	s := a.sessions.get(q.Session, forget)
	if s == nil {
		fail(w, http.StatusGone, "AI session expired")
		return
	}
	if forget {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	v := a.views[s.mode]
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.ctx, cancel)
	defer func() { stop(); cancel() }()
	s.mu.Lock()
	node := s.nodes[q.Node]
	s.mu.Unlock()
	if node == nil {
		fail(w, http.StatusNotFound, "unknown summary")
		return
	}
	scope := node.scope
	if !v.matches(s, &scope) {
		fail(w, http.StatusConflict, review.ErrStale.Error())
		return
	}
	if source {
		page, err := outline.Source(ctx, a.repo, s.mode, scope, q.File, q.Page)
		if err != nil {
			summaryError(w, err)
			return
		}
		sendJSON(w, http.StatusOK, page)
		return
	}
	a.summarize(ctx, w, v, s, node, scope)
}

func (a *app) summarize(ctx context.Context, w http.ResponseWriter, v *view, s *summarySession, node *summaryNode, scope outline.Scope) {
	// Never hold a view or session lock during a scan or provider request.
	s.mu.Lock()
	switch {
	case !node.expandable:
		s.mu.Unlock()
		fail(w, http.StatusUnprocessableEntity, "no smaller groups")
		return
	case node.groups != nil:
		s.mu.Unlock()
		sendJSON(w, http.StatusOK, map[string]any{"groups": node.groups, "cached": true})
		return
	case node.busy:
		s.mu.Unlock()
		fail(w, http.StatusTooManyRequests, "summary in progress")
		return
	case len(s.nodes) > 1024:
		s.mu.Unlock()
		fail(w, http.StatusUnprocessableEntity, "summary limit reached")
		return
	}
	node.busy = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); node.busy = false; s.mu.Unlock() }()

	plan, err := outline.Prepare(ctx, a.repo, s.mode, scope)
	if err != nil {
		summaryError(w, err)
		return
	}
	if !v.matches(s, nil) {
		summaryError(w, review.ErrStale)
		return
	}
	result, err := s.client.Summarize(ctx, s.lang, plan.Items())
	if err != nil {
		sendJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "usage": result.Usage, "requested": true})
		return
	}
	if !v.matches(s, nil) || ctx.Err() != nil {
		sendJSON(w, http.StatusConflict, map[string]any{"error": review.ErrStale.Error(), "usage": result.Usage, "requested": true})
		return
	}
	s.mu.Lock()
	for _, g := range result.Groups {
		scope, detail := plan.Combine(g.IDs)
		id := rand.Text()
		s.nodes[id] = &summaryNode{scope: scope, expandable: detail.Expandable}
		group := topic{Detail: detail, ID: id, Title: g.Title, Impact: g.Impact}
		if detail.Files > 1 {
			// Include a short, local path list for the file rail. Pick the
			// largest edit among these as the topic's visible example.
			size := -1
			for _, f := range scope.Files[:min(provider.MaxItems, detail.Files)] {
				group.Paths = append(group.Paths, f.Path)
				if changes := f.Added + f.Deleted; changes > size {
					group.Path, size = f.Path, changes
				}
			}
		}
		node.groups = append(node.groups, group)
	}
	s.mu.Unlock()
	sendJSON(w, http.StatusOK, map[string]any{"groups": node.groups, "usage": result.Usage, "cached": false})
}

func summaryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, review.ErrStale):
		fail(w, http.StatusConflict, review.ErrStale.Error())
	case errors.Is(err, outline.ErrPage):
		fail(w, http.StatusBadRequest, outline.ErrPage.Error())
	case errors.Is(err, outline.ErrEmpty), errors.Is(err, review.ErrNotText):
		fail(w, http.StatusUnprocessableEntity, outline.ErrEmpty.Error())
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		fail(w, http.StatusRequestTimeout, "summary interrupted")
	default:
		fail(w, http.StatusUnprocessableEntity, "unable to read changes")
	}
}
