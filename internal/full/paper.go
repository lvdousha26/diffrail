package full

import (
	"slices"
	"strings"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
)

// References are independent of tree membership. Two claims can point to
// the same experiment without duplicating it in the coverage count.
type PaperLink struct {
	Role, Note string
	Scope      outline.Scope
}

type paperRef struct {
	role, note string
	leaf       *Node
}

// Forward references can reach another root. Resolve them only after every
// leaf was matched, dropping links whose source disappeared.
type paperRestore struct {
	leaves  []*Node
	pending map[*Node][]provider.Link
}

func (r *paperRestore) bind(n *Node, links []provider.Link) {
	if len(links) == 0 {
		return
	}
	if r.pending == nil {
		r.pending = make(map[*Node][]provider.Link)
	}
	r.pending[n] = links
}

func (r *paperRestore) resolve() {
	for n, links := range r.pending {
		for _, link := range links {
			if leaf := r.leaves[link.ID-1]; leaf != nil {
				n.links = append(n.links, paperRef{link.Role, link.Note, leaf})
			}
		}
	}
}

func (n *Node) PaperLinks() []PaperLink {
	var out []PaperLink
	for _, ref := range n.links {
		out = append(out, PaperLink{ref.role, ref.note, ref.leaf.scope})
	}
	return out
}

// A leaf response can only cite itself. Packet-local IDs must not survive
// a cache hit or a retry with a new set of IDs.
func (n *Node) setLeafLinks(g provider.Group) {
	for _, l := range g.Links {
		if l.ID == g.IDs[0] {
			n.links = append(n.links, paperRef{l.Role, l.Note, n})
		}
	}
}

// Show one short hint per role to the next merge. Use that same choice
// when following a citation back down through an intermediate topic.
func (n *Node) representative(role string) paperRef {
	var pick paperRef
	choose := func(node *Node) {
		for _, ref := range node.links {
			if ref.role == role && (pick.leaf == nil ||
				!strings.ContainsAny(pick.note, "0123456789") && strings.ContainsAny(ref.note, "0123456789")) {
				pick = ref
			}
		}
	}
	choose(n)
	if pick.leaf == nil {
		visitLeaves(n.Children, choose)
	}
	return pick
}

func linkTopics(topics []*Node, groups []provider.Group, inputs []*Node) {
	// Resolve the whole batch before modifying a reused singleton. Otherwise
	// a later group could follow an earlier group's new cross-reference.
	refs := make([][]paperRef, len(groups))
	for i, g := range groups {
		for _, link := range g.Links {
			child := inputs[link.ID-1]
			ref := child.representative(link.Role)
			if len(child.Children) == 0 && (ref.leaf == nil || ref.leaf == child) {
				ref = paperRef{link.Role, link.Note, child}
			}
			// A branch ID does not identify a specific experiment. Keep
			// its representative's original note and location together.
			// Without a matching role there is no reliable destination.
			if ref.leaf != nil {
				refs[i] = addReference(refs[i], ref)
			}
		}
	}
	for i, n := range topics {
		if len(refs[i]) == 0 {
			continue
		}
		// A one-child group is flattened. Keep its own citations too,
		// without storing a second copy of a role at the same location.
		for _, prior := range n.links {
			refs[i] = addReference(refs[i], prior)
		}
		n.Title, n.Impact = groups[i].Title, groups[i].Impact
		n.links = refs[i]
	}
}

func addReference(refs []paperRef, ref paperRef) []paperRef {
	if len(refs) == provider.MaxLinks || slices.ContainsFunc(refs, func(prev paperRef) bool {
		return ref.leaf == prev.leaf && ref.role == prev.role
	}) {
		return refs
	}
	return append(refs, ref)
}

// A merge never resends paper text. Mark available roles and favor short
// experimental results and caveats over a repeated claim or method.
func addPaperHints(items []provider.Item, nodes []*Node) {
	remaining, count := maxQuoteBytes, 0
	for _, role := range []string{"evidence", "limit", "method", "claim"} {
		for i, node := range nodes {
			ref := node.representative(role)
			if ref.leaf == nil {
				continue
			}
			hint := "\n" + role
			if len(hint) > remaining {
				continue
			}
			if count < maxQuotes && len(hint)+2+len(ref.note) <= remaining &&
				!strings.Contains(items[i].Evidence, ref.note) && !strings.Contains(items[i].Label, ref.note) {
				hint += ": " + ref.note
				count++
			}
			items[i].Evidence += hint
			remaining -= len(hint)
		}
	}
}
