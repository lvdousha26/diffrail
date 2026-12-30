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
		s.nodes[id] = &summaryNode{depth: depth, sources: sources, children: n.Children, expandable: n.Detail.Expandable}
		g := topic{ID: id, Title: n.Title, Impact: n.Impact, Detail: n.Detail}
		g.locate(sources)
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
	if s.job == nil {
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
	if q.Cursor == nil {
		p, err = s.job.Plan(ctx, a.repo, s.mode, scope.Files)
	} else {
		p, err = s.job.Step(ctx, *q.Cursor, q.Budget)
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
		if root.groups == nil {
			root.groups = s.topics(s.job.Roots(), 1)
		}
		groups = root.groups
		s.mu.Unlock()
	}
	sendJSON(w, http.StatusOK, struct {
		full.Progress
		Groups []topic `json:"groups,omitempty"`
	}{p, groups})
}
