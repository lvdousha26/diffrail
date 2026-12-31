package paper

import (
	"regexp"
	"strings"
)

var (
	// Text extraction can place a heading and its first sentence on one line.
	inlineAbstract = regexp.MustCompile(`(?i)^(?:\**(?:abstract|摘\s*要)\**\s*[:：.—–-]|【摘\s*要】|\\abstract\{)`)
	citation       = regexp.MustCompile(`(?i)\[\d{1,4}(?:[, –-]+\d{1,4})*\]|\\(?:cite[pt]?|parencite|textcite)\*?[\[{]|\bet al\.?,?\s+\(?(?:19|20)\d\d\b`)
)

// Detector collects independent structural clues during the existing section
// pass. The zero value is ready to use. It retains no text or document name.
type Detector struct {
	lines                                int
	abstract, references, cited, related bool
	intro, method, evidence, limit, end  bool
}

// Observe receives a trimmed line outside code fences. Bound the extra work
// even for a large non-paper with many short lines or very long paragraphs.
func (d *Detector) Observe(text string) {
	if d.lines >= maxSections || d.IsPaper() || text == "" || strings.HasPrefix(text, "%") {
		return
	}
	d.lines++
	prefix := text[:min(len(text), 256)]
	d.abstract = d.abstract || inlineAbstract.MatchString(prefix)
	d.references = d.references || strings.HasPrefix(text, `\bibliography{`) ||
		strings.HasPrefix(text, `\begin{thebibliography}`) || strings.HasPrefix(text, `\printbibliography`)
	// A numbered entry in a reference list is not an in-text citation.
	if !d.references && !d.cited && (strings.ContainsAny(prefix, `[\`) || strings.Contains(prefix, "et al")) {
		d.cited = citation.MatchString(prefix)
	}

	title, role := Heading(text)
	if title == "" {
		// Some survey titles are not navigation headings. PDF text can
		// also have extra spacing between the characters of a short title.
		if len(text) > 48 {
			return
		}
		title = strings.Trim(text, "* :：")
	}
	title = strings.TrimSpace(title[len(numbered.FindString(title)):])
	if title != "" && title[0] >= 0x80 && strings.ContainsAny(title, " \t　") {
		title = strings.Join(strings.Fields(title), "")
		_, role = Heading(title)
	}
	switch strings.ToLower(title) {
	case "abstract", "摘要":
		d.abstract = true
	case "references", "bibliography", "参考文献":
		d.references = true
	case "related work", "literature review", "相关工作", "文献综述":
		d.related = true
	case "introduction", "引言", "绪论":
		d.intro = true
	case "conclusion", "conclusions", "结论", "结论与展望":
		d.end = true
	}
	switch role {
	case "method":
		d.method = true
	case "evidence":
		d.evidence = true
	case "limit":
		d.limit = true
	}
}

func (d *Detector) IsPaper() bool {
	// Surveys may lack experiments. Conversely a short study may have
	// neither an abstract nor a bibliography, but a full research structure.
	if d.abstract && d.references {
		return d.intro || d.related || d.cited || d.method || d.evidence || d.end
	}
	if d.abstract && d.method && d.evidence {
		return true
	}
	// A README can easily contain Architecture, Benchmarks and References.
	// Look for corroborating literature signals before trusting that outline.
	if (d.abstract || d.references) && (d.related || d.cited) {
		return d.intro || d.method || d.evidence || d.end
	}
	return d.intro && d.method && d.evidence && d.end && (d.limit || d.cited)
}
