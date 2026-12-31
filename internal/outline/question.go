package outline

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

const (
	questionItems = 4
	questionBytes = 1024 // Includes the label of each excerpt.
)

// Evidence keeps navigation local. Only Item goes to the provider.
type Evidence struct {
	Item       provider.Item
	Path       string
	Old, New   int
	File, Page int
}

type questionFile struct {
	scope       Scope
	index, rank int
}

type passage struct {
	Evidence
	score, rank, first int
}

var questionWord = regexp.MustCompile(`[a-z_][a-z_0-9]{2,}|\p{Han}{2,}`)

func questionPathRank(name, question string, terms []string) int {
	if name == "" {
		return 0
	}
	name = strings.ToLower(name)
	base := path.Base(name)
	switch {
	case strings.Contains(question, name):
		return 2 + len(name) // A full path outranks a matching suffix.
	case strings.Contains(question, base):
		return 2
	case slices.Contains(terms, strings.TrimSuffix(base, path.Ext(base))):
		return 1
	}
	return 0
}

// QuestionEvidence probes only files in the supplied topic. A path in a
// question can change their order but can never add a source or widen a span.
func QuestionEvidence(ctx context.Context, repo *review.Repo, mode string, scopes []Scope, question string) ([]Evidence, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	question = strings.ToLower(strings.ReplaceAll(question, `\`, "/"))
	var terms []string
	for _, term := range questionWord.FindAllString(question, 32) {
		switch term {
		case "the", "and", "what", "why", "how", "does", "this", "that", "for", "with", "from", "are", "can":
			continue
		}
		if !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	var files []questionFile
	index := 0
	for _, s := range scopes {
		for i, f := range s.Files {
			if f.CanSummarize() && !sensitive(f) {
				single := Scope{Files: s.Files[i : i+1], spans: s.spans}
				rank := max(questionPathRank(f.Path, question, terms), questionPathRank(f.OldPath, question, terms))
				files = append(files, questionFile{single, index, rank})
			}
			index++
		}
	}
	slices.SortStableFunc(files, func(a, b questionFile) int { return cmp.Compare(b.rank, a.rank) })
	var choices []passage
	for _, file := range files[:min(len(files), 2*questionItems)] {
		best, err := file.passages(ctx, repo, mode, terms)
		if errors.Is(err, review.ErrNotText) {
			continue // Discard even a valid prefix on a late encoding error.
		}
		if err != nil {
			return nil, err
		}
		// Prefer explicitly named files. For equal matches, give each
		// file one slot before adding more excerpts from the same file.
		best[0].rank, best[0].first = file.rank, 1
		choices = append(choices, best...)
	}
	if len(choices) == 0 {
		return nil, ErrEmpty
	}
	slices.SortStableFunc(choices, func(a, b passage) int {
		return cmp.Or(cmp.Compare(b.rank, a.rank), cmp.Compare(b.score, a.score), cmp.Compare(b.first, a.first))
	})
	out := make([]Evidence, min(len(choices), questionItems))
	for i := range out {
		out[i] = choices[i].Evidence
		out[i].Item.ID = i + 1
	}
	return out, nil
}

func questionMatch(text string, terms []string) (score, offset int) {
	lower := strings.ToLower(text)
	longest := 0
	for _, term := range terms {
		if pos := strings.Index(lower, term); pos >= 0 {
			score += len(term)
			if len(term) > longest {
				offset, longest = pos, len(term)
			}
		}
	}
	return score, offset
}

// Redact the intact passage before clipping. Preserve the diff marker on
// very long lines even if a matching symbol is near the end of the line.
func questionExcerpt(raw string, limit int, terms []string) string {
	body := Redact(raw)
	if len(body) <= limit {
		return body
	}
	marker, rest, _ := strings.Cut(body, " ")
	_, hit := questionMatch(rest, terms)
	if hit >= limit/2 {
		prefix := marker + " …"
		start := min(hit-limit/3, len(rest)-limit+len(prefix))
		for start < len(rest) && !utf8.RuneStart(rest[start]) {
			start++
		}
		body = prefix + rest[start:]
	}
	return truncate(body, limit)
}

func (file questionFile) passages(ctx context.Context, repo *review.Repo, mode string, terms []string) ([]passage, error) {
	f := file.scope.Files[0]
	label := "Excerpt · " + truncate(Redact(f.Path), maxLabel)
	limit := questionBytes - len(label)
	base := Evidence{Path: f.Path, File: file.index, Item: provider.Item{Label: label, Partial: true}}
	var best []passage
	var text strings.Builder
	var current passage
	flush := func() {
		if text.Len() == 0 {
			return
		}
		if len(best) < questionItems || current.score > best[len(best)-1].score {
			current.Item.Evidence = questionExcerpt(text.String(), limit, terms)
			best = append(best, current)
			slices.SortStableFunc(best, func(a, b passage) int { return cmp.Compare(b.score, a.score) })
			best = best[:min(len(best), questionItems)]
		}
		text.Reset()
	}
	detail := Detail{Reading: f.Reading}
	previous, count := -1, 0
	err := walkRecords(ctx, repo, mode, file.scope, modelInput, func(index int, line review.Change) error {
		// Source pages count selected records, not physical lines or the
		// original indices before filtering disjoint spans.
		if line.Hunk || index != previous+1 || count%pageSize == 0 || text.Len()+len(line.Text)+24 > limit {
			flush()
		}
		if text.Len() == 0 {
			current = passage{Evidence: base}
			current.Page = count / pageSize
		}
		score, _ := questionMatch(line.Text, terms)
		if text.Len() == 0 || score > current.score {
			current.Old, current.New, current.score = line.Old, line.New, score
		}
		sign, number := detail.countLine(line)
		fmt.Fprintf(&text, "%c%d %s\n", sign, number, line.Text)
		previous = index
		count++
		return nil
	})
	if err != nil {
		return nil, err
	}
	flush()
	if len(best) == 0 {
		base.Item.Label = truncate(Redact(fileLabel(f)), maxLabel)
		base.Item.Evidence = "Metadata only."
		return []passage{{Evidence: base}}, nil
	}
	return best, nil
}
