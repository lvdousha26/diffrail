package paper

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Keep figure and table namespaces distinct. A panel (Fig. 2b) refers to
// its parent caption, but a section number (Fig. 2.1) remains significant.
var (
	number    = regexp.MustCompile(`((?i:\b(?:fig(?:ure)?|tab(?:le)?)s?\.?)|[图表])[ \t~\x{00a0}]*([A-Z]?\d{1,4}(?:[.-]\d{1,3}){0,2}[a-z]?|[IVXL]{1,6})\b`)
	tableRow  = regexp.MustCompile(`\t|\|.*\||\s[+-]?\d+(?:\.\d+)?%?(?:\s|$)`)
	prose     = regexp.MustCompile(`^(?:(?i:shows?|illustrates?|depicts?|presents?|summarizes?|reports?|compares?|lists?|provides?|gives?|displays?|demonstrates?|includes?|in|is|and|of|for|we|above|below)\b|显示|展示|说明|表明|给出|可见|所示|为|和|与|中)`)
	float     = regexp.MustCompile(`\\begin\{(figure|table)\*?\}`)
	label     = regexp.MustCompile(`\\label\{([a-zA-Z0-9.:_-]{1,80})\}`)
	reference = regexp.MustCompile(`\\(?:ref|autoref|[cC]ref)\*?\{([a-zA-Z0-9.:_-]{1,80})\}`)
	caption   = regexp.MustCompile(`\\caption\*?(?:\[[^]]*\])?\{`)
)

func eachNumber(s string, visit func(key string, start, end int)) {
	for _, m := range number.FindAllStringSubmatchIndex(s, maxHits) {
		name := "Fig. "
		prefix := s[m[2]:m[3]]
		if prefix == "表" || prefix[0] == 'T' || prefix[0] == 't' {
			name = "Table "
		}
		id := strings.TrimRight(s[m[4]:m[5]], "abcdefghijklmnopqrstuvwxyz")
		visit(name+id, m[0], m[1])
	}
}

// FigureIDs gives local ordering hints only. LaTeX references are kept in
// their original case because the label names are case-sensitive.
func FigureIDs(text string) []string {
	var ids []string
	add := func(key string) {
		if len(ids) < maxHits && !slices.Contains(ids, key) {
			ids = append(ids, key)
		}
	}
	eachNumber(text, func(key string, _, _ int) { add(key) })
	if strings.Contains(text, `\`) {
		for _, re := range []*regexp.Regexp{reference, label} {
			for _, m := range re.FindAllStringSubmatch(text, maxHits) {
				if strings.HasPrefix(m[1], "fig") || strings.HasPrefix(m[1], "tab") {
					add(m[1])
				}
			}
		}
	}
	return ids
}

type scanner struct {
	*Index
	fence string
	tex   struct {
		kind, key string
		caption   Hit
	}
	lastCaption int // one-based occurrence position
	wantTitle   bool
}

func (b *scanner) scan(line int, s string) {
	if strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~") {
		tail := strings.TrimLeft(s, s[:1])
		if b.fence == "" {
			b.fence = s[:len(s)-len(tail)]
		} else if tail == "" && strings.HasPrefix(s, b.fence) {
			b.fence = ""
		}
		return
	}
	if s == "" || b.fence != "" || strings.HasPrefix(s, "%") {
		return
	}
	if title, role := Heading(s); title != "" && len(b.sections) < maxSections {
		b.sections = append(b.sections, section{line, title, role})
		b.lastCaption = 0
	}
	if len(b.occurrences) >= maxOccurrences {
		return
	}
	if b.lastCaption != 0 {
		h := &b.occurrences[b.lastCaption-1].Hit
		row := strings.HasPrefix(h.Label, "Table ") && tableRow.MatchString(s)
		if line == h.End+1 && line-h.Line <= maxRows && (b.wantTitle || row) && !number.MatchString(s) {
			h.Text, h.End = clip(h.Text+" "+s), line
			b.wantTitle = false
		} else {
			b.lastCaption = 0
		}
	}
	if strings.Contains(s, `\`) {
		b.latex(line, s)
	}
	s = strings.TrimLeft(s, "*_")
	eachNumber(s, func(key string, start, end int) {
		isCaption := start == 0 && captionSuffix(s[end:])
		h := Hit{Line: line, End: line, Text: clip(s), Label: key, Caption: isCaption}
		if h.Caption && len(b.occurrences) < maxOccurrences {
			b.lastCaption = len(b.occurrences) + 1
			b.wantTitle = strings.Trim(s[end:], " *_:.-：、—") == ""
		}
		b.add(key, h)
	})
}

func captionSuffix(rest string) bool {
	rest = strings.TrimLeft(rest, "*_")
	first, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || strings.ContainsRune(":.-：、—", first) ||
		strings.TrimSpace(rest) != rest && !prose.MatchString(strings.TrimSpace(rest))
}

func (b *scanner) add(key string, h Hit) {
	if len(b.occurrences) < maxOccurrences {
		b.occurrences = append(b.occurrences, occurrence{h, key})
	}
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	n := 0
	for i := range s {
		if n == 239 {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

func (b *scanner) latex(line int, s string) {
	for _, m := range reference.FindAllStringSubmatch(s, maxHits) {
		b.add(m[1], Hit{Line: line, End: line, Text: clip(s)})
	}
	if start := float.FindStringSubmatch(s); start != nil {
		b.tex.kind = start[1]
		b.tex.key, b.tex.caption = "", Hit{}
	}
	if b.tex.kind == "" {
		return
	}
	if pos := caption.FindStringIndex(s); pos != nil {
		text, _, _ := strings.Cut(s[pos[1]:], `\label{`)
		b.tex.caption = Hit{Line: line, End: line, Text: clip(strings.TrimSuffix(text, "}")), Caption: true}
	}
	if key := label.FindStringSubmatch(s); key != nil {
		b.tex.key = key[1]
	}
	if b.tex.key != "" && b.tex.caption.Caption {
		b.tex.caption.Label = b.tex.key
		b.add(b.tex.key, b.tex.caption)
		b.tex.kind = ""
	}
	if strings.Contains(s, `\end{`+b.tex.kind) {
		b.tex.kind = ""
	}
}
