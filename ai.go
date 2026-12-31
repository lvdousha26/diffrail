package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lvdousha26/diffrail/internal/full"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/paper"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Each tab has a separate short-lived credential and tree. A session is
// pinned to a single provider, comparison and set of allowed paths.
type summarySessions struct {
	mu      sync.Mutex
	entries map[string]*summarySession
	closed  bool
}

type summarySession struct {
	client          *provider.Client
	mode, tag, lang string
	path, revision  string
	ctx             context.Context
	cancel          context.CancelFunc
	expiry          *time.Timer
	lastUse         time.Time
	memo            *full.Memo
	quick           *quickMemo
	providerID      string
	savedID         string
	disk            *topicCache
	twoLevels       bool
	startup         bool
	fullReview      bool
	contextTokens   int
	direct          *directReview
	skipped         int
	root            *summaryNode
	job             *full.Job
	operation       sync.Mutex
	questions       questionHistory
	figures         figureHistory
	paper           bool
	book            *paperBook
	risks           riskScan

	mu    sync.Mutex
	nodes map[string]*summaryNode
}

type summaryNode struct {
	title, impact string
	paper         *paperCard
	depth         int
	pages         map[int][]topic
	pageCount     int
	scope         outline.Scope
	expandable    bool
	busy          bool
	groups        []topic
	sources       []outline.Scope
	children      []*full.Node
	evidence      []full.Evidence
}

type topic struct {
	outline.Detail
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Impact string     `json:"impact"`
	Paths  []string   `json:"paths,omitempty"`
	Ranges [][][4]int `json:"ranges,omitempty"`
	Paper  *paperCard `json:"paper,omitempty"`
	Groups []topic    `json:"groups,omitempty"`
}

const sessionLifetime = 30 * time.Minute
const maxTopicDepth = 4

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

// Called with ss.mu held. A different window or DSH process can replace or
// delete the saved settings. Never silently switch a running review to them.
func (ss *summarySessions) lookup(id string) *summarySession {
	s := ss.entries[id]
	if s != nil && s.savedID != "" && !currentProfile(s.savedID) {
		ss.remove(id)
		return nil
	}
	return s
}

func (ss *summarySessions) get(id string, forget bool) *summarySession {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if forget {
		s := ss.entries[id]
		ss.remove(id)
		return s
	}
	s := ss.lookup(id)
	if s != nil {
		s.lastUse = time.Now()
	}
	return s
}

type summaryConfig struct {
	modelSettings
	Session       string `json:"session"`
	Mode          string `json:"mode"`
	Tag           string `json:"tag"`
	Path          string `json:"path"`
	Lang          string `json:"lang"`
	Full          bool   `json:"full"`
	Smart         bool   `json:"smart"`
	Paper         bool   `json:"paper"`
	ContextTokens int    `json:"contextTokens"`
	Persist       bool   `json:"persist"`
	TwoLevels     bool   `json:"twoLevels"`
	Startup       bool   `json:"startup"`
}

// An automatic request may only use the saved model for a quick, cached
// review of the open source. It cannot reuse temporary credentials.
func (q summaryConfig) validStartup(kind string) bool {
	return q.TwoLevels && q.Persist && q.SavedID != "" && q.Key == "" && q.Session == "" &&
		(q.Path == "" || kind == "document")
}

// startSummary only authorizes a scope. No model request is made here.
func (a *app) startSummary(w http.ResponseWriter, r *http.Request) {
	var q summaryConfig
	if !decodeRequest(w, r, 64<<10, &q) {
		return
	}
	v := a.views[q.Mode]
	if v == nil || q.Paper && a.repo.Kind != "document" || (q.Lang != "zh" && q.Lang != "en") || q.Tag == "" || !q.validContext() ||
		q.TwoLevels && q.Full || q.Startup && !q.validStartup(a.repo.Kind) ||
		(q.Session != "" && q.modelSettings != (modelSettings{})) {
		fail(w, http.StatusBadRequest, "invalid AI settings")
		return
	}
	v.mu.Lock()
	files, tag, probe := v.files, v.tag, v.probe
	v.mu.Unlock()
	if _, ok := files[q.Path]; q.Tag != tag || q.Path != "" && !ok {
		fail(w, http.StatusConflict, review.ErrStale.Error())
		return
	}
	scope, skipped := summaryScope(files, q.Path)
	if len(scope.Files) == 0 {
		fail(w, http.StatusUnprocessableEntity, outline.ErrEmpty.Error())
		return
	}
	s := q.newSession(scope, files[q.Path].Revision, skipped)
	if err := s.indexPaper(r.Context(), a.repo); err != nil {
		summaryError(w, err)
		return
	}
	ss := &a.sessions
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.closed {
		fail(w, http.StatusGone, "source expired")
		return
	}
	if q.Session != "" {
		previous := ss.lookup(q.Session)
		if previous == nil {
			fail(w, http.StatusGone, "AI session expired")
			return
		}
		s.client = previous.client
		s.providerID = previous.providerID
		s.savedID = previous.savedID
		if s.lang == previous.lang && s.mode == previous.mode && s.paper == previous.paper && q.Persist == (previous.disk != nil) {
			s.memo = previous.memo
			s.quick = previous.quick
		}
		ss.remove(q.Session)
	} else {
		if q.SavedID != "" {
			restore := q.restore
			if q.Startup {
				restore = q.restoreStartup
			}
			if err := restore(); err != nil {
				profileFailure(w, err)
				return
			}
			s.savedID = q.SavedID
		}
		client, err := provider.New(q.BaseURL, q.Model, q.Key)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.client = client
		s.providerID = fingerprint(strings.TrimSpace(q.BaseURL), strings.TrimSpace(q.Model))
	}
	if len(ss.entries) >= 8 {
		fail(w, http.StatusTooManyRequests, "too many AI sessions")
		return
	}
	s.configure(a.repo, probe, q.Persist)
	id := ss.register(s)
	sendJSON(w, http.StatusOK, map[string]any{"session": id, "files": len(scope.Files), "skipped": skipped})
}

func reviewable(f review.File) bool {
	return f.CanSummarize() && !outline.SensitivePath(f.Path) && !outline.SensitivePath(f.OldPath)
}

func summaryScope(files map[string]review.File, path string) (outline.Scope, int) {
	var scope outline.Scope
	skipped := 0
	for _, f := range files {
		if path != "" && f.Path != path {
			continue
		}
		if !reviewable(f) {
			skipped++
			continue
		}
		scope.Files = append(scope.Files, f)
	}
	slices.SortFunc(scope.Files, func(a, b review.File) int { return cmp.Compare(a.Path, b.Path) })
	return scope, skipped
}

func (q summaryConfig) newSession(scope outline.Scope, revision string, skipped int) *summarySession {
	s := &summarySession{mode: q.Mode, tag: q.Tag, lang: q.Lang, paper: q.Paper, twoLevels: q.TwoLevels, startup: q.Startup,
		path: q.Path, revision: revision, fullReview: q.Full, contextTokens: q.ContextTokens, skipped: skipped}
	s.root = &summaryNode{scope: scope, expandable: true}
	s.nodes = map[string]*summaryNode{"root": s.root}
	return s
}

func (s *summarySession) indexPaper(ctx context.Context, repo *review.Repo) error {
	if !s.paper {
		return nil
	}
	if len(s.root.scope.Files) != 1 {
		return outline.ErrEmpty
	}
	index, err := paper.Build(ctx, repo, s.mode, s.root.scope.Files[0])
	if err == nil {
		s.book = &paperBook{index, repo}
	}
	return err
}

func (s *summarySession) configure(repo *review.Repo, probe string, persist bool) {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.client = s.client.WithWindow(s.contextTokens)
	s.client.SetSource(repo.Kind)
	if s.paper {
		s.client.SetSource("paper")
	}
	if s.quick == nil {
		s.quick = &quickMemo{results: make(map[[32]byte][]provider.Group)}
	}
	if s.fullReview && s.memo == nil {
		s.memo = &full.Memo{}
	}
	if persist {
		s.disk = &topicCache{
			owner:      s.ctx,
			source:     cacheSource(repo, probe),
			namespace:  fingerprint(s.providerID, s.lang, s.mode, s.path),
			generation: cacheGeneration.Load(),
		}
		if s.paper {
			s.disk.namespace = fingerprint(s.disk.namespace, "paper-v1")
		}
	}
}

// Caller holds ss.mu. An incomplete cache lookup never owns a session slot.
func (ss *summarySessions) register(s *summarySession) string {
	if ss.entries == nil {
		ss.entries = make(map[string]*summarySession)
	}
	id := rand.Text()
	s.lastUse = time.Now()
	s.expiry = time.AfterFunc(sessionLifetime, func() { ss.expire(id) })
	ss.entries[id] = s
	return id
}

type summaryQuery struct {
	CacheOnly bool   `json:"cacheOnly"`
	Session   string `json:"session"`
	Node      string `json:"node"`
	File      int    `json:"file"`
	Page      int    `json:"page"`
	Cursor    *int   `json:"cursor"`
	Budget    int    `json:"budget"`
	Purge     bool   `json:"purge"`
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

func (s *summarySession) requestContext(r *http.Request) (context.Context, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

func (a *app) summary(w http.ResponseWriter, r *http.Request) {
	var q summaryQuery
	if !decodeRequest(w, r, 1024, &q) {
		return
	}
	forget := r.URL.Path == "/api/ai/forget"
	source := r.URL.Path == "/api/ai/source"
	step := r.URL.Path == "/api/ai/step"
	plan := r.URL.Path == "/api/ai/plan"
	summarize := r.URL.Path == "/api/ai/summarize"
	if q.Session == "" || q.CacheOnly && !summarize || q.Purge && !forget || (q.Node == "") != (plan || step || forget) || !source && q.File != 0 || !source && !summarize && q.Page != 0 ||
		step != (q.Cursor != nil) || step && *q.Cursor < 0 || q.Budget < 0 || !step && q.Budget != 0 {
		fail(w, http.StatusBadRequest, "invalid summary request")
		return
	}
	s := a.sessions.get(q.Session, forget)
	if s == nil {
		fail(w, http.StatusGone, "AI session expired")
		return
	}
	if forget {
		if q.Purge && s.disk != nil && purgeCache(s.disk.source+"-") != nil {
			fail(w, http.StatusInternalServerError, errCache.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	v := a.views[s.mode]
	ctx, cancel := s.requestContext(r)
	defer cancel()
	if plan || step {
		a.fullReview(ctx, w, v, s, q)
		return
	}
	s.mu.Lock()
	node := s.nodes[q.Node]
	if source && node == nil {
		node = s.risks.nodes[q.Node]
	}
	s.mu.Unlock()
	if node == nil {
		fail(w, http.StatusNotFound, "unknown summary")
		return
	}
	scope := node.scope
	if source && len(node.sources) != 0 {
		if q.File < 0 || q.File >= len(node.sources) {
			summaryError(w, outline.ErrPage)
			return
		}
		scope, q.File = node.sources[q.File], 0
	}
	if !v.matchBranch(s, node, &scope) {
		fail(w, http.StatusConflict, review.ErrStale.Error())
		return
	}
	if source {
		page, err := outline.Source(ctx, a.repo, s.mode, scope, q.File, q.Page)
		if err != nil {
			summaryError(w, err)
			return
		}
		if len(node.sources) != 0 {
			page.Files = len(node.sources)
		}
		sendJSON(w, http.StatusOK, page)
		return
	}
	a.summarize(ctx, w, v, s, node, scope, q)
}

func (a *app) summarize(ctx context.Context, w http.ResponseWriter, v *view, s *summarySession, node *summaryNode, scope outline.Scope, q summaryQuery) {
	page := q.Page
	// Never hold a view or session lock during a scan or provider request.
	s.mu.Lock()
	if node.depth == maxTopicDepth-1 && len(node.children) > 0 {
		groups, pages, err := s.blockPage(node, page)
		s.mu.Unlock()
		if err != nil {
			summaryError(w, err)
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{"groups": groups, "pages": pages, "cached": true})
		return
	}
	if page != 0 {
		s.mu.Unlock()
		summaryError(w, outline.ErrPage)
		return
	}
	if len(node.children) != 0 && node.groups == nil {
		node.groups = s.topics(node.children, node.depth+1)
		node.children = nil
	}
	switch {
	case !node.expandable:
		s.mu.Unlock()
		fail(w, http.StatusUnprocessableEntity, "no smaller groups")
		return
	case node.groups != nil:
		s.mu.Unlock()
		sendJSON(w, http.StatusOK, map[string]any{"groups": node.groups, "cached": true})
		return
	case s.fullReview && len(node.evidence) == 0:
		s.mu.Unlock()
		summaryError(w, full.ErrNotReady)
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

	if len(node.evidence) != 0 {
		s.expandDirect(ctx, w, v, node, q.CacheOnly)
		return
	}
	input, err := s.quickPlan(ctx, a.repo, scope)
	if err != nil {
		summaryError(w, err)
		return
	}
	if !v.matchBranch(s, node, &scope) {
		summaryError(w, review.ErrStale)
		return
	}
	result, cached, err := s.quickResult(ctx, node, input, q.CacheOnly)
	if errors.Is(err, errStartupDisabled) {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	if err != nil {
		sendJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "usage": result.Usage, "requested": true})
		return
	}
	if !v.matchBranch(s, node, &scope) || ctx.Err() != nil {
		sendJSON(w, http.StatusConflict, map[string]any{"error": review.ErrStale.Error(), "usage": result.Usage, "requested": !cached})
		return
	}
	if q.CacheOnly && !cached {
		sendJSON(w, http.StatusOK, map[string]bool{"miss": true})
		return
	}
	s.mu.Lock()
	s.quickTopics(node, input.plan, result)
	s.mu.Unlock()
	if node == s.root && !q.CacheOnly {
		s.rememberReview(ctx)
	}
	sendJSON(w, http.StatusOK, map[string]any{"groups": node.groups, "usage": result.Usage, "cached": cached, "cacheWarning": s.cacheWarning()})
}

// Bind both levels to the same root sample. IDs and citation offsets are
// relative to that sample, not to the position within the parent topic.
func (s *summarySession) quickTopics(node *summaryNode, plan outline.Plan, result provider.Result) {
	groups := result.Groups
	if len(result.Topics) != 0 {
		groups = result.Topics
	}
	for _, g := range groups {
		group := s.quickTopic(plan, g, node.depth+1)
		if len(result.Topics) != 0 {
			for _, id := range g.IDs {
				group.Groups = append(group.Groups, s.quickTopic(plan, result.Groups[id-1], node.depth+2))
			}
			parent := s.nodes[group.ID]
			parent.groups = group.Groups
			parent.expandable, group.Expandable = true, true
		}
		node.groups = append(node.groups, group)
	}
}

func (s *summarySession) quickTopic(plan outline.Plan, g provider.Group, depth int) topic {
	scope, detail := plan.Combine(g.IDs)
	id := rand.Text()
	detail.Expandable = detail.Expandable && depth < maxTopicDepth && len(plan) > 1
	s.nodes[id] = &summaryNode{scope: scope, depth: depth, expandable: detail.Expandable, title: g.Title, impact: g.Impact}
	group := topic{Detail: detail, ID: id, Title: g.Title, Impact: g.Impact}
	group.locate([]outline.Scope{scope})
	if s.paper {
		s.cite(&group, mapLinks(g, len(plan), func(id int) outline.Scope {
			single, _ := plan.Combine([]int{id})
			return single
		}))
	}
	return group
}

func summaryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, review.ErrStale):
		fail(w, http.StatusConflict, review.ErrStale.Error())
	case errors.Is(err, outline.ErrPage):
		fail(w, http.StatusBadRequest, outline.ErrPage.Error())
	case errors.Is(err, full.ErrNotReady), errors.Is(err, full.ErrLimit), errors.Is(err, provider.ErrWindow):
		fail(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, outline.ErrEmpty), errors.Is(err, review.ErrNotText):
		fail(w, http.StatusUnprocessableEntity, outline.ErrEmpty.Error())
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		fail(w, http.StatusRequestTimeout, "summary interrupted")
	default:
		fail(w, http.StatusUnprocessableEntity, "unable to read changes")
	}
}
