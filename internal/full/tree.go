package full

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"

	"github.com/lvdousha26/diffrail/internal/affinity"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
)

// Memo lives with the credential. Only validated summaries are reusable;
// ranges and line numbers are rebuilt from the current Git snapshot.
type Memo struct {
	mu        sync.Mutex
	entries   map[string][]provider.Group
	order     []string
	next      int
	all, file history
	filePath  string
}

func (m *Memo) get(key string) []provider.Group {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[key]
}

func (m *Memo) put(key string, groups []provider.Group) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[string][]provider.Group)
	}
	if _, ok := m.entries[key]; !ok {
		if len(m.order) == 2*maxBlocks {
			delete(m.entries, m.order[m.next])
			m.order[m.next] = key
			m.next = (m.next + 1) % len(m.order)
		} else {
			m.order = append(m.order, key)
		}
	}
	m.entries[key] = groups
}

type Node struct {
	Title, Impact string
	Detail        outline.Detail
	Children      []*Node
	links         []paperRef
	signals       affinity.Signals
	scope         outline.Scope
	key           string
	height        int
}

// Sources materializes only the visible topics' disjoint ranges. Keeping a
// second copy of all file metadata at every tree level is unnecessary.
func (n *Node) Sources() []outline.Scope {
	if len(n.Children) == 0 {
		return []outline.Scope{n.scope}
	}
	var leaves []outline.Scope
	visitLeaves(n.Children, func(leaf *Node) {
		leaves = append(leaves, leaf.scope)
	})
	return outline.MergeScopes(leaves)
}

func visitLeaves(nodes []*Node, visit func(*Node)) {
	for _, node := range nodes {
		if len(node.Children) == 0 {
			visit(node)
		} else {
			visitLeaves(node.Children, visit)
		}
	}
}

// Distribute the tail over the other batches. With 13 children this yields
// 7+6 instead of 12+1. Every merge shrinks a group of 5–12 to at most four.
func batchSize(n int) int {
	count := (n + provider.MaxItems - 1) / provider.MaxItems
	return (n + count - 1) / count
}

func signalsOf(nodes []*Node) []affinity.Signals {
	parts := make([]affinity.Signals, len(nodes))
	for i, n := range nodes {
		parts[i] = n.signals
	}
	return parts
}

// Order a whole level once, treating each reused subtree as indivisible.
// Doing this again on each remaining suffix would make large jobs quadratic.
func relatedOrder(nodes []*Node) []*Node {
	ordered := make([]*Node, len(nodes))
	for i, index := range affinity.Order(signalsOf(nodes)) {
		ordered[i] = nodes[index]
	}
	return ordered
}

func (j *Job) mergeInput() ([]provider.Item, string) {
	items := make([]provider.Item, batchSize(len(j.level)))
	children := j.level[:len(items)]
	for i, node := range children {
		items[i] = provider.Item{ID: i + 1, Label: node.Title, Evidence: node.Impact}
	}
	if j.paper {
		addPaperHints(items, children)
	} else {
		addLeafQuotes(j.lang, items, children)
	}
	outline.AddRelationHints(items, signalsOf(children), batchBytes)
	data, _ := json.Marshal(items) // Only string, integer and boolean fields.
	digest := sha256.Sum256(data)
	return items, "merge:" + hex.EncodeToString(digest[:])
}

// Both a fresh merge and a restored topic use only current child metadata.
func branch(title, impact string, children []*Node) *Node {
	n := &Node{Title: title, Impact: impact, Children: children}
	n.signals = affinity.Union(signalsOf(children))
	n.Detail.Expandable = true
	for _, child := range children {
		n.Detail.Reading = n.Detail.Reading || child.Detail.Reading
		n.Detail.Lines += child.Detail.Lines
		n.Detail.Added += child.Detail.Added
		n.Detail.Deleted += child.Detail.Deleted
		n.height = max(n.height, child.height+1)
	}
	return n
}

func (j *Job) combine(groups []provider.Group, size int) {
	start := len(j.next)
	for _, g := range groups {
		if len(g.IDs) == 1 {
			j.next = append(j.next, j.level[g.IDs[0]-1])
			continue
		}
		children := make([]*Node, len(g.IDs))
		for i, id := range g.IDs {
			children[i] = j.level[id-1]
		}
		j.next = append(j.next, branch(g.Title, g.Impact, children))
	}
	if j.paper {
		linkTopics(j.next[start:], groups, j.level[:size])
		if start == 0 && size == len(j.level) {
			j.finalMerge = false
		}
	}
	j.level = j.level[size:]
	if len(j.level) == 0 {
		j.level, j.next = j.next, nil
		if len(j.level) > provider.MaxItems {
			j.level = relatedOrder(j.level)
		}
	}
}

// Estimate future reductions from typical short titles and impacts. Once
// generated, their actual text is used for every pre-request budget check.
func (j *Job) mergeEstimate() int {
	total := 0
	final := j.finalMerge
	for n, next := len(j.level), len(j.next); n > 4 || final; {
		size := batchSize(n)
		if next == 0 && size == n {
			final = false
		}
		total += 600 + 90*size
		if j.paper {
			// Reserve room for role hints and citations in future replies.
			total += 50*size + 200
		}
		next += (size + 2) / 3
		n -= size
		if n == 0 {
			n, next = next, 0
		}
	}
	return total
}
