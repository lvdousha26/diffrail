package main

import (
	"slices"
	"strings"

	"github.com/lvdousha26/diffrail/internal/full"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/paper"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

type paperBook struct {
	index *paper.Index
	repo  *review.Repo
}

type paperCard struct {
	Page  int           `json:"page"`
	Links []paperSource `json:"links"`
}

type paperSource struct {
	Role       string `json:"role"`
	Note       string `json:"note"`
	Line       int    `json:"line"`
	End        int    `json:"end"`
	Page       int    `json:"page"`
	SourcePage int    `json:"sourcePage"`
	Section    string `json:"section"`
	Local      bool   `json:"local"`
}

// Use the input IDs from this exact request. In particular, a citation can
// refer to another topic's source without changing the primary partition.
func mapLinks(g provider.Group, size int, scope func(int) outline.Scope) []full.PaperLink {
	var links []full.PaperLink
	for _, l := range g.Links {
		if l.Valid(size) {
			links = append(links, full.PaperLink{Role: l.Role, Note: l.Note, Scope: scope(l.ID)})
		}
	}
	return links
}

func (b *paperBook) source(role, note string, start, end int, local bool) paperSource {
	start, end = b.index.Trim(start, end)
	return paperSource{
		Role: role, Note: redactedLine(strings.Join(strings.Fields(note), " "), 240),
		Line: start, End: end, Page: b.repo.PDFPageForLine(start),
		SourcePage: outline.SourcePage(b.index.Record(start)),
		Section:    redactedLine(b.index.Section(start), 88), Local: local,
	}
}

// Keep primary membership intact for expansion. Source browsing and follow-up
// questions can additionally use references that the user sees on the card.
func (s *summarySession) cite(t *topic, links []full.PaperLink) {
	if !s.paper {
		return
	}
	b := s.book
	card := &paperCard{Page: b.repo.PDFPageForLine(t.New), Links: []paperSource{}}
	t.Paper = card
	node := s.nodes[t.ID]
	node.paper = card
	sources := slices.Clone(node.sources)
	if len(sources) == 0 {
		sources = []outline.Scope{node.scope}
	}
	for _, link := range links {
		ranges := link.Scope.Ranges()
		if len(ranges) == 0 {
			continue
		}
		// Sampled ranges can span several sections. Prefer the range of
		// the matching role; never treat an LLM number as a page/line.
		pick := ranges[0]
		for _, r := range ranges {
			if b.index.Role(r[2]) == link.Role {
				pick = r
				break
			}
		}
		card.Links = append(card.Links, b.source(link.Role, link.Note, pick[2], pick[3], false))
		sources = append(sources, link.Scope)
	}
	node.sources = outline.MergeScopes(sources)
	// A local caption is a navigation hint. It must never masquerade as
	// model evidence or automatically authorize sending a picture.
	seen := make(map[int]bool)
	var mentions []paper.Hit
	remaining := 4
	add := func(hit paper.Hit) {
		note := hit.Text
		if len(paper.FigureIDs(note)) == 0 {
			note = hit.Label + " · " + note
		}
		card.Links = append(card.Links, b.source("figure", note, hit.Line, hit.End, true))
		remaining--
	}
	for _, r := range node.sources[0].Ranges() {
		for _, hit := range b.index.Find(r[2], r[3]) {
			if seen[hit.Line] {
				continue
			}
			seen[hit.Line] = true
			if hit.Caption {
				add(hit)
			} else {
				mentions = append(mentions, hit)
			}
			if remaining == 0 {
				return
			}
		}
	}
	for _, hit := range mentions {
		if remaining == 0 {
			break
		}
		add(hit)
	}
}
