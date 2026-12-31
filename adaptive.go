package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"slices"

	"github.com/lvdousha26/diffrail/internal/full"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

func (q summaryConfig) validContext() bool {
	if !q.Smart {
		return q.ContextTokens == 0
	}
	n := q.ContextTokens
	return q.Full && n >= 8192 && n <= 131072 && n&(n-1) == 0
}

// A direct review borrows the full scanner's verified, redacted blocks.
// Only this live session owns the evidence. Cached partitions reference
// fingerprints, never filenames, line numbers or the original source.
type directReview struct {
	full.Progress
	evidence []full.Evidence
	items    []provider.Item
	hash     [32]byte
	groups   []provider.Group
	// When refreshing, one short unchanged topic can stand for several IDs.
	members [][]int
	// For a compacted paper topic, retain only the citations we included
	// in that topic's short summary. Never guess a leaf from its position.
	citations [][]provider.Link
}

type directSnapshot struct {
	keys   []string
	groups []provider.Group
}

func directKey(evidence []full.Evidence) [32]byte {
	h := sha256.New()
	io.WriteString(h, "smart/v1:")
	for _, e := range evidence {
		io.WriteString(h, e.Key()) // fixed-size hex fingerprints
	}
	return [32]byte(h.Sum(nil))
}

func (s *summarySession) planDirect(p full.Progress) (full.Progress, error) {
	evidence, err := s.job.Evidence()
	if err != nil || len(evidence) == 0 {
		return p, err
	}
	items := full.DirectItems(evidence)
	cost, fits := s.client.SmartEstimate(s.lang, items)
	if !fits {
		// Keep the ready batch queue. No second pass through Git or files.
		return p, nil
	}
	d := &directReview{Progress: p, evidence: evidence, items: items, hash: directKey(evidence)}
	d.Strategy = "direct"
	d.groups = s.partition(d.hash, len(evidence), provider.ValidSmart)
	if d.groups != nil {
		cost, d.Reused, d.Covered = 0, p.Total, p.Total
	} else {
		s.quick.mu.Lock()
		previous := s.quick.last
		s.quick.mu.Unlock()
		if previous != nil && !s.paper {
			cost = d.reuse(s, previous, cost)
		}
	}
	d.Estimate, d.NextCost = cost, cost
	s.direct, s.job = d, nil
	return d.Progress, nil
}

// Keep each unchanged sibling intact on a live edit. Match occurrences,
// not just distinct hashes: the same code can appear twice in a file.
func (d *directReview) reuse(s *summarySession, prev *directSnapshot, cost int) int {
	available := make(map[string][]int)
	for i, e := range d.evidence {
		available[e.Key()] = append(available[e.Key()], i+1)
	}
	matched := make([]int, len(prev.keys))
	for i, key := range prev.keys {
		if ids := available[key]; len(ids) != 0 {
			matched[i], available[key] = ids[0], ids[1:]
		}
	}
	var stable []provider.Group
	for _, g := range prev.groups {
		ids := make([]int, len(g.IDs))
		for k, id := range g.IDs {
			ids[k] = matched[id-1]
		}
		if !slices.Contains(ids, 0) {
			g.IDs = ids
			stable = append(stable, g)
		}
	}
	return d.compact(s, stable, cost)
}

// A retry can refer to an earlier topic as a single item. Keep the
// mapping to the actual source IDs through every narrowing step.
func (d *directReview) original(ids []int) []int {
	if d.members == nil {
		return ids
	}
	var original []int
	for _, id := range ids {
		original = append(original, d.members[id-1]...)
	}
	return original
}

func (d *directReview) originalLinks(links []provider.Link) []provider.Link {
	if d.members == nil {
		return links
	}
	var mapped []provider.Link
	for _, link := range links {
		i := link.ID - 1
		if len(d.members[i]) == 1 {
			link.ID = d.members[i][0]
			mapped = append(mapped, link)
			continue
		}
		for _, prior := range d.citations[i] {
			if prior.Role == link.Role {
				mapped = append(mapped, prior)
				break
			}
		}
	}
	return mapped
}

func (d *directReview) compact(s *summarySession, stable []provider.Group, cost int) int {
	if len(stable) == 0 {
		return cost
	}
	used := make([]bool, len(d.items))
	var items []provider.Item
	var members [][]int
	var citations [][]provider.Link
	reused := 0
	for _, g := range stable {
		for _, id := range g.IDs {
			used[id-1] = true
		}
		ids := d.original(g.IDs)
		reused += len(ids)
		item := provider.Item{ID: len(items) + 1, Label: "[summary] " + g.Title, Evidence: g.Impact}
		var carried []provider.Link
		for _, ref := range d.originalLinks(g.Links) {
			if slices.Contains(ids, ref.ID) && !slices.ContainsFunc(carried, func(l provider.Link) bool { return l.Role == ref.Role }) {
				item.Evidence += "\n" + ref.Role + " " + ref.Note
				carried = append(carried, ref)
			}
		}
		citations = append(citations, carried)
		items = append(items, item)
		members = append(members, ids)
	}
	for i, item := range d.items {
		if !used[i] {
			if d.members == nil {
				// Hints in the original prompt refer to obsolete IDs.
				item = d.evidence[i].Item
			} else if len(d.members[i]) > 1 || item.Label != d.evidence[d.members[i][0]-1].Item.Label {
				reused += len(d.members[i])
			}
			item.ID = len(items) + 1
			items = append(items, item)
			var carried []provider.Link
			if d.citations != nil {
				carried = d.citations[i]
			}
			citations = append(citations, carried)
			members = append(members, d.original([]int{i + 1}))
		}
	}
	if len(items) == 1 && len(d.evidence) > 1 {
		return cost
	}
	next, fits := s.client.SmartEstimate(s.lang, items)
	if !fits || d.Calls == 0 && next >= cost {
		return cost
	}
	d.members, d.items, d.Reused, d.citations = members, items, reused, citations
	return next
}

func (s *summarySession) directStep(ctx context.Context, q summaryQuery) (full.Progress, error) {
	d := s.direct
	p := d.Progress
	if q.Cursor == nil {
		p.Phase = "ready"
		return p, nil
	}
	if *q.Cursor > p.Cursor {
		return full.Progress{}, full.ErrNotReady
	}
	if *q.Cursor < p.Cursor || p.Phase == "done" {
		return p, nil
	}
	if q.Budget > 0 && p.NextCost > q.Budget-p.Spent {
		p.Phase = "budget"
		return p, nil
	}
	if err := ctx.Err(); err != nil {
		return full.Progress{}, err
	}
	if d.groups == nil {
		result, err := s.client.Smart(ctx, s.lang, d.items)
		d.Account(result.Usage, d.NextCost)
		if err != nil {
			d.NextCost = d.compact(s, result.Partial, d.NextCost)
			d.Phase, d.Error, d.Failed = "error", err.Error(), p.Total-d.Reused
			return d.Progress, nil
		}
		d.groups = result.Groups
		for i, g := range d.groups {
			d.groups[i].IDs = d.original(g.IDs)
			d.groups[i].Links = d.originalLinks(g.Links)
		}
		s.savePartition(ctx, d.hash, d.groups)
	}
	return s.finishDirect(), nil
}

// A restored smart review must also be a baseline for incremental edits.
func (s *summarySession) finishDirect() full.Progress {
	d := s.direct
	keys := make([]string, len(d.evidence))
	for i, e := range d.evidence {
		keys[i] = e.Key()
	}
	s.quick.mu.Lock()
	s.quick.last = &directSnapshot{keys, d.groups}
	s.quick.mu.Unlock()
	d.Phase, d.Error, d.Covered, d.NextCost, d.Failed = "done", "", d.Total, 0, 0
	d.members, d.items, d.citations = nil, nil, nil
	return d.Progress
}

// Call with s.mu held. A drill-down always partitions a strictly smaller
// set, with the same four-level ceiling as the other review modes.
func (s *summarySession) directTopics(evidence []full.Evidence, groups []provider.Group, depth int) []topic {
	out := make([]topic, 0, len(groups))
	for _, g := range groups {
		child := make([]full.Evidence, 0, len(g.IDs))
		for _, id := range g.IDs {
			child = append(child, evidence[id-1])
		}
		detail, sources := full.DirectSources(child)
		detail.Expandable = len(child) > 1 && depth < maxTopicDepth
		id := rand.Text()
		s.nodes[id] = &summaryNode{depth: depth, sources: sources, evidence: child, expandable: detail.Expandable, title: g.Title, impact: g.Impact}
		t := topic{ID: id, Title: g.Title, Impact: g.Impact, Detail: detail}
		t.locate(sources)
		if s.paper {
			s.cite(&t, mapLinks(g, len(evidence), func(id int) outline.Scope {
				_, one := full.DirectSources(evidence[id-1 : id])
				return one[0]
			}))
		}
		out = append(out, t)
	}
	return out
}

func (s *summarySession) expandDirect(ctx context.Context, w http.ResponseWriter, v *view, node *summaryNode, cacheOnly bool) {
	key := directKey(node.evidence)
	groups := s.partition(key, len(node.evidence), provider.ValidSmart)
	cached := groups != nil
	if cacheOnly && !cached {
		sendJSON(w, http.StatusOK, map[string]bool{"miss": true})
		return
	}
	var usage *provider.Usage
	if !cached {
		items := full.DirectItems(node.evidence)
		if _, fits := s.client.SmartEstimate(s.lang, items); !fits {
			summaryError(w, provider.ErrWindow)
			return
		}
		result, err := s.client.Smart(ctx, s.lang, items)
		usage = result.Usage
		if err != nil {
			sendJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "usage": usage, "requested": true})
			return
		}
		groups = result.Groups
		s.savePartition(ctx, key, groups)
	}
	if !v.matchBranch(s, node, &outline.Scope{}) || ctx.Err() != nil {
		sendJSON(w, http.StatusConflict, map[string]any{"error": review.ErrStale.Error(), "usage": usage, "requested": !cached})
		return
	}
	s.mu.Lock()
	node.groups = s.directTopics(node.evidence, groups, node.depth+1)
	s.mu.Unlock()
	sendJSON(w, http.StatusOK, map[string]any{"groups": node.groups, "cached": cached, "usage": usage, "cacheWarning": s.cacheWarning()})
}
