package outline

import (
	"github.com/lvdousha26/diffrail/internal/affinity"
	"github.com/lvdousha26/diffrail/internal/provider"
)

// RelatedItems uses only the redacted excerpts being sent. A representative
// can differ from the first path kept by the scope for navigation.
func (p Plan) RelatedItems() []provider.Item {
	items := p.Items()
	if len(items) < 2 {
		return items
	}
	parts := make([]affinity.Signals, len(items))
	for i, item := range items {
		if item.Evidence == "" {
			continue
		}
		path := p[i].detail.Path
		if p[i].samplePath != "" {
			path = p[i].samplePath
		}
		parts[i] = affinity.Extract(Redact(path), "", item.Evidence)
	}
	AddRelationHints(items, parts, maxItems*maxLabel)
	return items
}

// AddRelationHints annotates sequential IDs without adding items or moving
// evidence. Drop a hint rather than truncate a label or enlarge a full batch.
func AddRelationHints(items []provider.Item, parts []affinity.Signals, extraBytes int) {
	if len(items) != len(parts) || extraBytes <= 0 {
		return
	}
	for i, hint := range affinity.Hints(parts) {
		if hint == "" {
			continue
		}
		suffix := " [" + hint + "]"
		if len(suffix) <= extraBytes && len(items[i].Label)+len(suffix) <= maxLabel {
			items[i].Label += suffix
			extraBytes -= len(suffix)
		}
	}
}
