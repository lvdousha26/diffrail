package provider

import (
	"encoding/json"
	"strings"
)

const MaxLinks = 6

// Reserve roughly one short citation per leaf and one per role for topics.
// The response cap additionally covers long notes and the list of IDs.
func (c *Client) linkEstimate(op operation, n int) int {
	if !c.Paper() {
		return 0
	}
	links := 0
	if op == tree || op == blocks {
		links += n
	}
	if op != blocks {
		links += 4 * min(4, n)
	}
	return 45 * links
}

// Link points to an item in this request, never a model-supplied file or
// page. Independent claims can cite the same result without duplicating IDs
// in the primary partition.
type Link struct {
	Role string `json:"role"`
	ID   int    `json:"id"`
	Note string `json:"note"`
}

func (l Link) Valid(n int) bool {
	switch l.Role {
	case "claim", "method", "evidence", "limit":
		return l.ID > 0 && l.ID <= n && shortLine(l.Note, 96)
	}
	return false
}

func (g Group) accepts(link Link, n int, leaf bool) bool {
	if !link.Valid(n) || leaf && (len(g.IDs) != 1 || link.ID != g.IDs[0]) {
		return false
	}
	for _, prev := range g.Links {
		if prev.Role == link.Role && prev.ID == link.ID {
			return false
		}
	}
	return true
}

// Drop unsupported citations independently. A failed citation does not
// warrant retrying all summaries or adding a guessed reference.
func (g *Group) readLinks(raw json.RawMessage, n int, leaf bool) {
	var rows []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &rows) != nil {
		return
	}
	for _, row := range rows {
		var link Link
		if !decodeContent(string(row), map[string]any{"role": &link.Role, "id": &link.ID, "note": &link.Note}) {
			continue
		}
		link.Note = strings.Trim(link.Note, " ")
		if g.accepts(link, n, leaf) {
			g.Links = append(g.Links, link)
			if len(g.Links) == MaxLinks {
				return
			}
		}
	}
}

// Cached groups must already be canonical. Never repair or mutate on disk
// reads. Validate against preceding links to enforce uniqueness.
func (g Group) validLinks(n int, leaf bool) bool {
	if len(g.Links) > MaxLinks {
		return false
	}
	links := g.Links
	for i, link := range links {
		g.Links = links[:i]
		if !g.accepts(link, n, leaf) {
			return false
		}
	}
	return true
}
