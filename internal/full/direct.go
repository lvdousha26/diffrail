package full

import (
	"github.com/lvdousha26/diffrail/internal/affinity"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
)

// The same local scan powers both strategies. Keep the normal batch plan
// intact until the caller knows the complete prompt fits its context.
type Evidence struct {
	Item provider.Item
	node *Node
}

func (e Evidence) Key() string { return e.node.key }

func (j *Job) Evidence() ([]Evidence, error) {
	if !j.ready || j.Reused != 0 || j.Total > provider.MaxSmartItems || j.Cursor != 0 {
		return nil, nil
	}
	all := make([]Evidence, 0, j.Total)
	for _, p := range j.queue {
		items, err := p.unpack()
		if err != nil {
			return nil, err
		}
		for i, item := range items {
			all = append(all, Evidence{item, p.nodes[i]})
		}
	}
	return all, nil
}

// Regenerate IDs and hints on the selected branch, so a drill-down never
// refers to a sibling or to positions in an earlier, smaller packet.
func DirectItems(evidence []Evidence) []provider.Item {
	items := make([]provider.Item, len(evidence))
	parts := make([]affinity.Signals, len(evidence))
	for i, e := range evidence {
		items[i], parts[i] = e.Item, e.node.signals
		items[i].ID = i + 1
	}
	outline.AddRelationHints(items, parts, 48*len(items))
	return items
}

func DirectSources(evidence []Evidence) (outline.Detail, []outline.Scope) {
	var detail outline.Detail
	scopes := make([]outline.Scope, len(evidence))
	for i, e := range evidence {
		d := e.node.Detail
		detail.Lines += d.Lines
		detail.Added += d.Added
		detail.Deleted += d.Deleted
		detail.Reading = d.Reading
		scopes[i] = e.node.scope
	}
	return detail, outline.MergeScopes(scopes)
}

// A packet that fits the byte cap can still exceed a small context. Use
// encoded token estimates to split it, including escaped characters, with
// room for outputs, the tree prompt and relationship hints.
func (j *Job) splitPacket(items []provider.Item, item provider.Item, size int) bool {
	// Even if every byte needs a six-byte JSON escape, most packets are
	// far below the window. Avoid repeated encoding on this fast path.
	if j.ContextTokens == 0 || len(items) == 0 || 3*size+4096 <= j.ContextTokens {
		return false
	}
	item.ID = len(items) + 1
	cost, err := j.client.Estimate(j.lang, append(items, item), false)
	if j.paper {
		// Estimate checks the actual leaf prompt and its response limit.
		// A larger TREE that does not fit falls back to those same leaves.
		return err != nil
	}
	return err != nil || cost+2560 > j.ContextTokens
}
