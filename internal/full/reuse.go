package full

import (
	"slices"

	"github.com/lvdousha26/diffrail/internal/provider"
)

// Keep only the last complete repository tree and the last single-file tree.
// Neither the scan's source pointers nor its positions survive in a recipe.
// Every branch has at least two children, so each tree has < 2*maxBlocks nodes.
type recipe struct {
	key, title, impact string
	children           []recipe
}

type history struct {
	roots  []recipe
	leaves map[string]*recipe
}

func (m *Memo) previous(path string) history {
	m.mu.Lock()
	defer m.mu.Unlock()
	if path == "" {
		return m.all
	}
	if m.filePath == path {
		return m.file
	}
	return history{}
}

func (h *history) record(nodes []*Node) []recipe {
	out := make([]recipe, len(nodes))
	for i, n := range nodes {
		r := &out[i]
		r.key, r.title, r.impact = n.key, n.Title, n.Impact
		if len(n.Children) == 0 {
			h.leaves[n.key] = r
		} else {
			r.children = h.record(n.Children)
		}
	}
	return out
}

func (j *Job) remember() {
	if len(j.level) == 0 {
		return
	}
	h := history{leaves: make(map[string]*recipe, j.Total)}
	h.roots = h.record(j.level)
	j.memo.setHistory(j.path, h)
}

func (m *Memo) setHistory(path string, h history) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if path == "" {
		m.all = h
	} else {
		m.file, m.filePath = h, path
	}
}

// Match one fresh leaf per occurrence, even if several hunks have identical
// evidence. A missing leaf invalidates only its ancestors. Their surviving
// children stay in the output for the next merge.
func (r recipe) restore(pool map[string][]*Node, out []*Node) ([]*Node, bool) {
	if len(r.children) == 0 {
		nodes := pool[r.key]
		if len(nodes) == 0 {
			return out, false
		}
		n := nodes[0]
		pool[r.key] = nodes[1:]
		// Repeated blocks may originally have received distinct wording.
		n.Title, n.Impact = r.title, r.impact
		return append(out, n), true
	}
	start, complete := len(out), true
	for _, child := range r.children {
		var ok bool
		out, ok = child.restore(pool, out)
		complete = complete && ok
	}
	if !complete {
		return out, false
	}
	n := branch(r.title, r.impact, slices.Clone(out[start:]))
	return append(out[:start], n), true
}

func (j *Job) reuse() {
	if len(j.prior.roots) == 0 {
		return
	}
	pool := make(map[string][]*Node, len(j.level))
	for _, n := range j.level {
		pool[n.key] = append(pool[n.key], n)
	}
	var kept []*Node
	for _, root := range j.prior.roots {
		kept, _ = root.restore(pool, kept)
	}
	j.prior = history{}
	// Unmatched additions retain scan order and their original packet pointers.
	for _, n := range j.level {
		if rest := pool[n.key]; len(rest) > 0 && rest[0] == n {
			kept = append(kept, n)
			pool[n.key] = rest[1:]
		}
	}
	if len(kept) == 1 && len(kept[0].Children) > 0 {
		kept = kept[0].Children
	}
	j.level = limitHeight(kept)
}

// A fresh tree takes at most ten rounds. Leave slack for small updates, but
// never grow a chain indefinitely by repeatedly wrapping old roots. Open
// only branches too tall for the remaining worst-case number of merge rounds.
const maxTreeHeight = 16

func limitHeight(nodes []*Node) []*Node {
	for len(nodes) > 4 {
		limit := maxTreeHeight
		for n := len(nodes); n > 4; {
			n = 4 * ((n + provider.MaxItems - 1) / provider.MaxItems)
			limit--
		}
		var next []*Node
		for i, n := range nodes {
			if n.height > limit {
				if next == nil {
					next = slices.Clone(nodes[:i])
				}
				next = append(next, n.Children...)
			} else if next != nil {
				next = append(next, n)
			}
		}
		if next == nil {
			break
		}
		nodes = next
	}
	return nodes
}
