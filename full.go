package main

import (
	"context"
	"crypto/rand"
	"net/http"

	"github.com/lvdousha26/diffrail/internal/full"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Ranges and paths stay in the local viewer. Quick groups may cover a list
// of whole files. A full group has one disjoint scope for each source file.
func (t *topic) locate(scopes []outline.Scope) {
	t.Files = 0
	for _, scope := range scopes {
		t.Files += len(scope.Files)
	}
	size := -1
	for i, scope := range scopes {
		ranges := scope.Ranges()
		if len(ranges) > 0 {
			if t.Ranges == nil {
				t.Ranges = make([][][4]int, t.Files)
			}
			t.Ranges[i] = ranges
		}
		for _, f := range scope.Files {
			if t.Files > 1 {
				t.Paths = append(t.Paths, f.Path)
			}
			if changes := f.Added + f.Deleted + f.Lines; changes > size {
				t.Path, size = f.Path, changes
				if len(ranges) > 0 {
					t.Old, t.New = ranges[0][0], ranges[0][2]
				}
			}
		}
	}
}

// Materialize the immediate children on the first visit. Expanding a
// completed full review only consumes local, already validated results.
func (s *summarySession) topics(nodes []*full.Node, depth int) []topic {
	groups := make([]topic, 0, len(nodes))
	for _, n := range nodes {
		sources := n.Sources()
		id := rand.Text()
		s.nodes[id] = &summaryNode{depth: depth, sources: sources, children: n.Children, expandable: n.Detail.Expandable, title: n.Title, impact: n.Impact}
		g := topic{ID: id, Title: n.Title, Impact: n.Impact, Detail: n.Detail}
		g.locate(sources)
		s.cite(&g, n.PaperLinks())
		groups = append(groups, g)
	}
	return groups
}

// On the fourth level every item opens its original lines. Page through
// all underlying blocks without requesting or exposing a deeper tree.
func (s *summarySession) blockPage(parent *summaryNode, page int) ([]topic, int, error) {
	if groups := parent.pages[page]; groups != nil {
		return groups, parent.pageCount, nil
	}
	nodes, pages, err := full.Page(parent.children, page)
	if err != nil {
		return nil, 0, err
	}
	if parent.pages == nil {
		parent.pages = make(map[int][]topic)
		parent.pageCount = pages
	}
	parent.pages[page] = s.topics(nodes, maxTopicDepth)
	return parent.pages[page], pages, nil
}

func (a *app) fullReview(ctx context.Context, w http.ResponseWriter, v *view, s *summarySession, q summaryQuery) {
	if !s.fullReview {
		summaryError(w, full.ErrNotReady)
		return
	}
	// Serialize steps, including replay after an interrupted response.
	// Neither a view refresh nor forgetting the credential takes this lock.
	s.operation.Lock()
	defer s.operation.Unlock()
	root := s.root
	scope := root.scope
	if !v.matches(s, &scope) {
		summaryError(w, review.ErrStale)
		return
	}
	var p full.Progress
	var err error
	if s.direct != nil {
		p, err = s.directStep(ctx, q)
	} else if q.Cursor == nil {
		if s.job == nil {
			s.initReview()
		}
		p, err = s.job.Plan(ctx, a.repo, s.mode, scope.Files)
		if err == nil && p.Phase == "ready" {
			s.risks.complete(s.job.Risks(), p.Scanned, p.Skipped)
			if s.contextTokens != 0 && p.Cursor == 0 && p.Total > 0 {
				p, err = s.planDirect(p)
			}
		}
	} else if s.job != nil {
		p, err = s.job.Step(ctx, *q.Cursor, q.Budget)
	} else {
		err = full.ErrNotReady
	}
	if err != nil {
		summaryError(w, err)
		return
	}
	if !v.matches(s, nil) || ctx.Err() != nil {
		summaryError(w, review.ErrStale)
		return
	}
	var groups []topic
	if p.Phase == "done" {
		s.mu.Lock()
		fresh := root.groups == nil
		if root.groups == nil {
			if s.direct != nil {
				root.groups = s.directTopics(s.direct.evidence, s.direct.groups, 1)
			} else {
				root.groups = s.topics(s.job.Roots(), 1)
			}
		}
		groups = root.groups
		s.mu.Unlock()
		if fresh && s.direct == nil && s.disk != nil && p.Calls > 0 {
			data, err := s.memo.Snapshot(s.path)
			if err != nil {
				s.disk.warning.Store(true)
			} else {
				s.disk.save(ctx, "tree", data)
			}
		}
		if fresh {
			s.rememberReview(ctx)
		}
	}
	sendJSON(w, http.StatusOK, struct {
		full.Progress
		Groups       []topic `json:"groups,omitempty"`
		CacheWarning bool    `json:"cacheWarning,omitempty"`
	}{p, groups, s.cacheWarning()})
}

// Disk reads belong to the per-job operation lock, never the session registry.
func (s *summarySession) initReview() {
	if s.disk != nil && !s.memo.HasHistory(s.path) {
		data := s.disk.load("tree", full.MaxSnapshotBytes)
		if data != nil && s.memo.Restore(s.path, data) != nil {
			s.disk.warning.Store(true)
		}
	}
	s.job = full.New(s.client, s.lang, s.skipped, s.memo, s.path)
	s.job.ContextTokens = s.contextTokens
}

func (s *summarySession) cacheWarning() bool {
	return s.disk != nil && s.disk.warning.Swap(false)
}
