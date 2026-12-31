package provider

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Accept a fence only around the whole reply. Never search arbitrary prose
// for something that looks like a valid answer.
func summaryJSON(text string) string {
	text = strings.TrimSpace(text)
	head, body, ok := strings.Cut(text, "\n")
	head = strings.TrimSpace(head)
	if ok && (head == "```" || strings.EqualFold(head, "```json")) && strings.HasSuffix(body, "\n```") {
		return strings.TrimSuffix(body, "\n```")
	}
	return text
}

// Keep repairs on the model boundary. Cached groups and question citations
// still use the strict integer-array schema. Invalid IDs remain as zero so
// we cannot accidentally turn a malformed multi-ID group into a valid leaf.
func modelIDs(raw json.RawMessage) []int {
	if len(raw) == 0 {
		return nil
	}
	values := []json.RawMessage{raw}
	if raw[0] == '[' {
		values = nil
		if json.Unmarshal(raw, &values) != nil {
			return nil
		}
	}
	ids := make([]int, len(values))
	for i, value := range values {
		s := string(value)
		if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
			s = s[1 : len(s)-1]
		}
		if id, err := strconv.Atoi(s); err == nil && id > 0 && strconv.Itoa(id) == s {
			ids[i] = id
		}
	}
	return ids
}

// Read IDs independently of title and impact. Even a malformed summary
// can make an otherwise valid sibling's ID ambiguous.
func modelGroups(raw json.RawMessage, n int, paper, leaf bool) []Group {
	var rows []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &rows) != nil || len(rows) > MaxSmartItems {
		return nil
	}
	groups := make([]Group, len(rows))
	for i, row := range rows {
		if row[0] != '{' {
			// A null or other non-object cannot claim a sibling's ID.
			// Leave an invalid row in place to reject the full partition.
			continue
		}
		var title, impact, ids, links json.RawMessage
		fields := map[string]any{"title": &title, "impact": &impact, "ids": &ids}
		if paper {
			fields["links"] = &links
		}
		if !decodeObject(string(row), fields) {
			// Repeated or unexpected keys make the partition ambiguous.
			return nil
		}
		g := &groups[i]
		g.IDs = modelIDs(ids)
		g.readLinks(links, n, leaf)
		if json.Unmarshal(title, &g.Title) != nil || json.Unmarshal(impact, &g.Impact) != nil {
			g.Title, g.Impact = "", ""
		}
	}
	return groups
}

// The only reusable part of a rejected reply is a complete independent
// leaf whose ID appears exactly once across all groups. Never infer IDs
// from order or assign one combined summary to several blocks.
func uniqueLeaves(groups []Group, n int) []Group {
	if n < 1 || n > MaxItems {
		return nil
	}
	var seen [MaxItems + 1]bool
	var leaves [MaxItems + 1]Group
	for _, g := range groups {
		for _, id := range g.IDs {
			if id < 1 || id > n {
				continue
			}
			if !seen[id] && len(g.IDs) == 1 && ValidText(g.Title, g.Impact) {
				leaves[id] = g
			} else {
				leaves[id] = Group{}
			}
			seen[id] = true
		}
	}
	var valid []Group
	for _, leaf := range leaves {
		if leaf.IDs != nil {
			valid = append(valid, leaf)
		}
	}
	return valid
}

// A rejected overview may still contain entire unambiguous subgroups.
// Only use these as hints for the next attempt, never as a final result.
func uniqueTopics(groups []Group, n int) []Group {
	if n < 2 || n > MaxSmartItems {
		return nil
	}
	counts := make([]int, n+1)
	for _, g := range groups {
		for _, id := range g.IDs {
			if id > 0 && id <= n {
				counts[id]++
			}
		}
	}
	var valid []Group
next:
	for _, g := range groups {
		if len(g.IDs) == 0 || len(g.IDs) >= n || !ValidText(g.Title, g.Impact) {
			continue
		}
		for _, id := range g.IDs {
			if id < 1 || id > n || counts[id] != 1 {
				continue next
			}
		}
		valid = append(valid, g)
	}
	return valid
}
