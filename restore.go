package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lvdousha26/diffrail/internal/full"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/profile"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// A checkout has a stable absolute directory across edits. For imports the
// directory is a display name, so also bind the cache to the actual content.
func cacheSource(repo *review.Repo, probe string) string {
	if repo.Kind == "" {
		probe = ""
	}
	return fingerprint(repo.Kind, repo.Dir, probe)
}

// The latest completed root remembers how to reconstruct its input, never
// any path or raw evidence. A changed unsampled file must also cause a miss.
type reviewHint struct {
	path                string
	Snapshot            string
	Full, Paper, Direct bool
	TwoLevels           bool
	ContextTokens       int
	Updated             int64
}

func viewFingerprint(scope outline.Scope) string {
	parts := make([]string, 0, 2*len(scope.Files))
	for _, file := range scope.Files {
		parts = append(parts, file.Path, file.Revision)
	}
	return fingerprint(parts...)
}

func hintKey(providerID, lang, mode, path string, paper bool) string {
	key := "last-review-v1"
	if paper {
		key = "last-paper-v1"
	}
	return fingerprint(key, providerID, lang, mode, path)
}

func (s *summarySession) rememberReview(ctx context.Context) {
	if s.disk == nil || s.savedID == "" || s.disk.warning.Load() {
		return
	}
	hint := reviewHint{Updated: time.Now().UnixNano(), Snapshot: viewFingerprint(s.root.scope),
		Full: s.fullReview, Paper: s.paper, Direct: s.direct != nil, ContextTokens: s.contextTokens,
		TwoLevels: s.twoLevels && !s.fullReview}
	data, _ := json.Marshal(hint)
	cache := topicCache{owner: s.ctx, source: s.disk.source, generation: s.disk.generation}
	cache.save(ctx, hintKey(s.providerID, s.lang, s.mode, s.path, s.paper), data)
	if cache.warning.Load() {
		s.disk.warning.Store(true)
	}
}

type restoreRequest struct {
	Mode, Tag, Lang, Path, BaseURL, Model, SavedID string
	Paper                                          *bool // Absent in older viewers, where either mode may be restored.
	TwoLevels                                      bool
}

// Restore accepts no key or model instructions. A missing cache or changed
// profile leaves the settings screen available for an explicit review.
func (a *app) restoreTopics(w http.ResponseWriter, r *http.Request) {
	var req restoreRequest
	if !decodeRequest(w, r, 64<<10, &req) {
		return
	}
	v := a.views[req.Mode]
	document := a.repo.Kind == "document"
	if v == nil || req.Tag == "" || req.Lang != "zh" && req.Lang != "en" || req.SavedID == "" ||
		req.Paper != nil && *req.Paper && !document {
		fail(w, http.StatusBadRequest, "invalid restore request")
		return
	}
	miss := func() { sendJSON(w, http.StatusOK, map[string]bool{"cached": false}) }
	ctx := r.Context()
	v.mu.Lock()
	files, tag, probe := v.files, v.tag, v.probe
	v.mu.Unlock()
	if _, ok := files[req.Path]; req.Tag != tag || req.Path != "" && !ok || ctx.Err() != nil {
		miss()
		return
	}
	cache := topicCache{source: cacheSource(a.repo, probe), generation: cacheGeneration.Load()}
	p, err := profile.Load()
	if err != nil || p.ID != req.SavedID || p.Model != req.Model || p.BaseURL != req.BaseURL {
		miss()
		return
	}
	client, err := provider.New(p.BaseURL, p.Model, p.Key)
	if err != nil {
		miss()
		return
	}
	providerID := fingerprint(p.BaseURL, p.Model)
	options := cache.restoreOptions(req, providerID, document)
	for _, opt := range options {
		if ctx.Err() != nil || cache.generation != cacheGeneration.Load() {
			break
		}
		q := summaryConfig{Mode: req.Mode, Lang: req.Lang, Tag: tag, Path: opt.path, Paper: opt.Paper,
			ContextTokens: opt.ContextTokens, Full: opt.Full, Smart: opt.ContextTokens != 0, TwoLevels: req.TwoLevels || opt.TwoLevels}
		scope, skipped := summaryScope(files, q.Path)
		if len(scope.Files) == 0 || opt.Direct && opt.Snapshot == "" && len(scope.Files) > provider.MaxSmartItems ||
			opt.Snapshot != "" && viewFingerprint(scope) != opt.Snapshot {
			continue
		}
		s := q.newSession(scope, files[q.Path].Revision, skipped)
		s.client, s.providerID, s.savedID = client, providerID, p.ID
		s.configure(a.repo, probe, true)
		progress, hit := s.restoreRoot(ctx, a.repo, opt)
		if !hit || ctx.Err() != nil || !v.matches(s, nil) || cache.generation != cacheGeneration.Load() {
			s.cancel()
			continue
		}
		ss := &a.sessions
		ss.mu.Lock()
		if ss.closed || len(ss.entries) >= 8 || !currentProfile(p.ID) || ctx.Err() != nil || cache.generation != cacheGeneration.Load() {
			ss.mu.Unlock()
			s.cancel()
			break
		}
		id := ss.register(s)
		ss.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		err = json.NewEncoder(w).Encode(map[string]any{"cached": true, "session": id, "files": len(scope.Files), "skipped": skipped, "path": s.path,
			"full": s.fullReview, "smart": q.Smart, "contextTokens": s.contextTokens, "paper": s.paper, "groups": s.root.groups, "progress": progress})
		if err != nil || ctx.Err() != nil {
			ss.get(id, true)
		}
		return
	}
	miss()
}

// Only older caches lack a root hint. Probe the directory for this source
// before preparing any excerpts. Do not read a checkout on a cold start.
func (c *topicCache) restoreOptions(req restoreRequest, providerID string, document bool) []reviewHint {
	paths := []string{""}
	if req.Path != "" {
		paths = append(paths, req.Path)
	}
	modes := []bool{false}
	if req.Paper != nil {
		modes[0] = *req.Paper
	} else if document {
		modes = append(modes, true)
	}
	var hints []reviewHint
	for _, path := range paths {
		for _, paper := range modes {
			data := c.load(hintKey(providerID, req.Lang, req.Mode, path, paper), 1024)
			if data == nil && paper {
				// Older viewers shared one hint key between both reading modes.
				data = c.load(hintKey(providerID, req.Lang, req.Mode, path, false), 1024)
			}
			if data == nil {
				continue
			}
			var h reviewHint
			if readJSON(bytes.NewReader(data), &h) != nil || h.Snapshot == "" || h.Direct && h.ContextTokens == 0 ||
				!(summaryConfig{Smart: h.ContextTokens != 0, Full: h.Full, ContextTokens: h.ContextTokens}).validContext() {
				return nil
			}
			if h.Paper == paper {
				h.path = path
				hints = append(hints, h)
			}
		}
	}
	// Multiple scopes or reading modes can match an older viewer.
	slices.SortStableFunc(hints, func(a, b reviewHint) int { return cmp.Compare(b.Updated, a.Updated) })
	if len(hints) > 0 || c.warning.Load() {
		return hints
	}
	root, err := openCache(false)
	if err != nil {
		return nil
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), c.source+"-") || !strings.HasSuffix(entry.Name(), ".drt") || !cacheName.MatchString(entry.Name()) {
			continue
		}
		var candidates []reviewHint
		for _, path := range paths {
			for _, paper := range modes {
				candidates = append(candidates, reviewHint{path: path, Paper: paper},
					reviewHint{path: path, Paper: paper, Full: true}, reviewHint{path: path, Paper: paper, Full: true, Direct: true, ContextTokens: 65536})
			}
		}
		return candidates
	}
	return nil
}

// Deliberately stop at Plan: neither a cache miss nor a partial tree may
// enter Step, Smart, Summarize or any other provider request.
func (s *summarySession) restoreRoot(ctx context.Context, repo *review.Repo, h reviewHint) (*full.Progress, bool) {
	if !h.Full {
		input, err := s.quickPlan(ctx, repo, s.root.scope)
		if err != nil {
			return nil, false
		}
		result, hit, _ := s.quickResult(ctx, s.root, input, true)
		legacy := !hit && s.twoLevels && !h.TwoLevels && len(input.items) > 1
		if legacy {
			result.Groups = s.partition(input.hash, len(input.items), provider.ValidPartition)
		}
		if result.Groups == nil || s.indexPaper(ctx, repo) != nil {
			return nil, false
		}
		s.quickTopics(s.root, input.plan, result)
		if legacy {
			return nil, s.restorePrefetched(ctx, repo)
		}
		return nil, true
	}
	var data []byte
	if !h.Direct {
		data = s.disk.load("tree", full.MaxSnapshotBytes)
		if data == nil || s.memo.Restore(s.path, data) != nil {
			return nil, false
		}
	}
	s.job = full.New(s.client, s.lang, s.skipped, s.memo, s.path)
	s.job.ContextTokens = s.contextTokens
	for {
		p, err := s.job.Plan(ctx, repo, s.mode, s.root.scope.Files)
		if err != nil || ctx.Err() != nil || h.Direct && p.Total > provider.MaxSmartItems {
			return nil, false
		}
		if p.Phase == "scan" {
			continue
		}
		if p.Total == 0 {
			return nil, false
		}
		s.risks.complete(s.job.Risks(), p.Scanned, p.Skipped)
		if h.Direct {
			p, err = s.planDirect(p)
			if err != nil || s.direct == nil || s.direct.groups == nil || s.indexPaper(ctx, repo) != nil {
				return nil, false
			}
			p = s.finishDirect()
			s.root.groups = s.directTopics(s.direct.evidence, s.direct.groups, 1)
		} else {
			if p.Strategy != "cached" || p.Covered != p.Total {
				return nil, false
			}
			// A partial recipe can contain all remaining leaves after a
			// deletion. Only an unchanged recipe is an exact cache hit.
			current, err := s.memo.Snapshot(s.path)
			if err != nil || !bytes.Equal(current, data) || s.indexPaper(ctx, repo) != nil {
				return nil, false
			}
			s.root.groups = s.topics(s.job.Roots(), 1)
		}
		if s.twoLevels && !s.restoreFullChildren() {
			return nil, false
		}
		p.Phase = "done"
		return &p, len(s.root.groups) > 0
	}
}

// Older quick reviews cached each prefetched branch independently. Only
// take this slower path when the single-entry two-level cache is absent.
func (s *summarySession) restorePrefetched(ctx context.Context, repo *review.Repo) bool {
	found := false
	for i := range s.root.groups {
		parent := &s.root.groups[i]
		if !parent.Expandable {
			continue
		}
		node := s.nodes[parent.ID]
		input, err := s.quickPlan(ctx, repo, node.scope)
		if err != nil {
			return false
		}
		result, hit, _ := s.quickResult(ctx, node, input, true)
		if !hit {
			return false
		}
		s.quickTopics(node, input.plan, result)
		parent.Groups = node.groups
		found = true
	}
	return found
}

// A direct review may have only a few cached branches. A miss lets the
// viewer request one opted-in quick sample, never a new full-text review.
func (s *summarySession) restoreFullChildren() bool {
	for i := range s.root.groups {
		parent := &s.root.groups[i]
		if !parent.Expandable {
			continue
		}
		node := s.nodes[parent.ID]
		if len(node.children) != 0 {
			node.groups = s.topics(node.children, node.depth+1)
			node.children = nil
		} else if len(node.evidence) != 0 {
			groups := s.partition(directKey(node.evidence), len(node.evidence), provider.ValidSmart)
			if groups == nil {
				return false
			}
			node.groups = s.directTopics(node.evidence, groups, node.depth+1)
		}
		parent.Groups = node.groups
	}
	return true
}
