package intake

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/lvdousha26/diffrail/internal/paper"
	"github.com/lvdousha26/diffrail/internal/review"
)

var heading = regexp.MustCompile(`^(?:#{1,6}\s+|\\(?:part|chapter|(?:sub){0,2}section|paragraph)\*?\{|(?:[0-9]+\.){0,4}[0-9]+\.?\s+\p{Lu}|第[零一二三四五六七八九十百0-9]+[章节]|(?:abstract|Abstract|ABSTRACT|摘要|Introduction|Conclusion|References|参考文献)\s*$)`)
var declaration = regexp.MustCompile(`^(?:(?:export|default|public|private|async|const|pub)\s+)*(?:func|def|fn|function|class|struct|interface|type|enum|impl)\s+`)

// Give the summarizer natural boundaries without changing physical line
// numbers or inventing a history. Long sections are also bounded by WalkBlocks.
func sections(lines []review.Change, ext string, singleDocument bool) bool {
	var detector paper.Detector
	pdf := strings.EqualFold(ext, ".pdf")
	page, size := 1, 0
	fence := ""
	for i := range lines {
		c := &lines[i]
		size += len(c.Text) + 1
		if c.Continued {
			continue
		}
		text := strings.TrimSpace(c.Text)
		if strings.HasPrefix(text, "```") || strings.HasPrefix(text, "~~~") {
			// A shorter fence, or one followed by an info string, is
			// content inside a longer fenced example.
			rest := strings.TrimLeft(text, text[:1])
			if fence == "" {
				fence = text[:len(text)-len(rest)]
			} else if rest == "" && strings.HasPrefix(text, fence) {
				fence = ""
			}
		} else if singleDocument && fence == "" && text != "" {
			// Reuse the section pass. The detector limits its own work.
			detector.Observe(text)
		}
		title := ""
		switch {
		case pdf && c.Text == "\f":
			page++
			title = "Page " + strconv.Itoa(page)
		case pdf && i == 0:
			title = "Page 1"
		case fence == "" && len(text) <= 256 && (heading.MatchString(text) || declaration.MatchString(c.Text)):
			title = text
		case size > 3200 && i > 0 && strings.TrimSpace(lines[i-1].Text) == "" && text != "":
			c.Hunk = true
		}
		if title != "" {
			c.Hunk = true
			c.Header = title
		}
		if c.Hunk {
			size = len(c.Text) + 1
		}
	}
	return detector.IsPaper()
}
