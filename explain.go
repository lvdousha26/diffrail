package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

type explainRequest struct {
	modelSettings
	Session  string `json:"session"`
	Mode     string `json:"mode"`
	Tag      string `json:"tag"`
	Lang     string `json:"lang"`
	Path     string `json:"path"`
	Revision string `json:"revision"`
	Node     string `json:"node"`
	Text     string `json:"text"`
	Context  string `json:"context"`
	Offset   *int   `json:"offset"` // Unicode code points in the original context.
}

func selectionLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func (q explainRequest) valid() bool {
	if q.Tag == "" || q.Lang != "zh" && q.Lang != "en" ||
		q.Session != "" && q.modelSettings != (modelSettings{}) ||
		utf8.RuneCountInString(q.Text) > provider.MaxExplainText || utf8.RuneCountInString(q.Context) > 8192 {
		return false
	}
	text := selectionLine(q.Text)
	line := selectionLine(q.Context)
	if text == "" || strings.IndexFunc(line, unicode.IsControl) >= 0 || !strings.Contains(line, text) {
		return false
	}
	if q.Offset != nil {
		offset, raw := *q.Offset, []rune(q.Context)
		if offset < 0 || offset >= len(raw) || !strings.HasPrefix(string(raw[offset:]), q.Text) {
			return false
		}
	}
	if q.Node != "" {
		return q.Node != "root" && q.Session != "" && q.Path == "" && q.Revision == ""
	}
	return q.Path != "" && q.Revision != ""
}

// Include overlapping matches ("aa" in "aaa"). Ignore the redaction markers
// themselves without shifting any subsequent byte offsets.
func selectionPositions(line, text string) []int {
	const mask = "[REDACTED]"
	line = strings.ReplaceAll(line, mask, strings.Repeat("\x00", len(mask)))
	var positions []int
	for i := 0; i < len(line); {
		at := strings.Index(line[i:], text)
		if at < 0 {
			break
		}
		positions = append(positions, i+at)
		i += at + 1
	}
	return positions
}

// Redact before cropping. A credential value can look harmless in isolation.
// If any occurrence disappears, the selection is ambiguous and stays local.
func (q explainRequest) excerpt() (text, excerpt string) {
	text = selectionLine(q.Text)
	plain := selectionLine(q.Context)
	safe := outline.Redact(selectionLine(outline.Redact(q.Context)))
	before, after := selectionPositions(plain, text), selectionPositions(safe, text)
	if len(before) == 0 || len(before) != len(after) || outline.Redact(q.Text) != q.Text || outline.Redact(text) != text {
		return "", ""
	}
	// Match the same occurrence after whitespace normalization and masking.
	// Never guess which copy to crop around when no offset was supplied.
	ordinal := 0
	if q.Offset != nil {
		prefix := string([]rune(q.Context)[:*q.Offset])
		ordinal = slices.Index(before, len(selectionLine(prefix+q.Text))-len(text))
		if ordinal < 0 {
			return "", ""
		}
	}
	const limit = provider.MaxExplainContext
	runes := []rune(safe)
	if len(runes) <= limit {
		return text, safe
	}
	if q.Offset == nil && len(before) > 1 {
		return text, ""
	}
	pos := utf8.RuneCountInString(safe[:after[ordinal]])
	padding := (limit - utf8.RuneCountInString(text)) / 2
	start := min(max(0, pos-padding), len(runes)-limit)
	return text, strings.TrimSpace(string(runes[start : start+limit]))
}

// A topic selection may send exactly one displayed field, never an arbitrary
// snippet passed off as a trusted title or paper reference.
func (n *summaryNode) hasSelection(line string) bool {
	if selectionLine(n.title) == line || selectionLine(n.impact) == line {
		return true
	}
	return n.paper != nil && slices.ContainsFunc(n.paper.Links, func(link paperSource) bool {
		return selectionLine(link.Note) == line
	})
}

func (a *app) explain(w http.ResponseWriter, r *http.Request) {
	var q explainRequest
	if !decodeRequest(w, r, 128<<10, &q) {
		return
	}
	v := a.views[q.Mode]
	if v == nil || !q.valid() {
		fail(w, http.StatusBadRequest, "invalid selection")
		return
	}
	text, excerpt := q.excerpt()
	if text == "" {
		fail(w, http.StatusUnprocessableEntity, "sensitive selection")
		return
	}

	ctx := r.Context()
	var s *summarySession
	var node *summaryNode
	var client *provider.Client
	if q.Session != "" {
		s = a.sessions.get(q.Session, false)
		if s == nil {
			fail(w, http.StatusGone, "AI session expired")
			return
		}
		if s.mode != q.Mode || s.lang != q.Lang || q.Node == "" && !slices.ContainsFunc(s.root.scope.Files, func(f review.File) bool {
			return f.Path == q.Path && f.Revision == q.Revision
		}) {
			fail(w, http.StatusForbidden, "selection outside review")
			return
		}
		if q.Node != "" {
			s.mu.Lock()
			node = s.nodes[q.Node]
			s.mu.Unlock()
			if node == nil {
				fail(w, http.StatusNotFound, "unknown summary")
				return
			}
			if !node.hasSelection(selectionLine(q.Context)) {
				fail(w, http.StatusBadRequest, "invalid selection")
				return
			}
		}
		var cancel context.CancelFunc
		ctx, cancel = s.requestContext(r)
		defer cancel()
		client, q.SavedID = s.client, s.savedID
	} else {
		if q.SavedID != "" {
			if err := q.restore(); err != nil {
				profileFailure(w, err)
				return
			}
		}
		var err error
		client, err = provider.New(q.BaseURL, q.Model, q.Key)
		if err != nil {
			profileFailure(w, err)
			return
		}
	}

	// Neither a paused refresh nor a slow reply should let a selection
	// survive a source switch, a changed file or a forgotten credential.
	var file review.File
	current := func() bool {
		if a.repo.Kind == "" {
			if _, _, err := v.refresh(ctx, a, q.Mode, false); err != nil {
				return false
			}
		}
		a.sessions.mu.Lock()
		closed := a.sessions.closed
		a.sessions.mu.Unlock()
		if closed || ctx.Err() != nil || s != nil && s.ctx.Err() != nil || q.SavedID != "" && !currentProfile(q.SavedID) {
			return false
		}
		v.mu.Lock()
		file = v.files[q.Path]
		tag := v.tag
		v.mu.Unlock()
		if tag != q.Tag {
			return false
		}
		if node != nil {
			scope := node.scope
			return v.matchBranch(s, node, &scope)
		}
		return file.Revision == q.Revision && (q.Mode == "staged" || a.repo.Current(file))
	}
	if !current() {
		summaryError(w, review.ErrStale)
		return
	}
	if node == nil && !reviewable(file) {
		fail(w, http.StatusUnprocessableEntity, "sensitive selection")
		return
	}
	result, err := client.Explain(ctx, q.Lang, text, excerpt)
	switch {
	case provider.IsInputError(err):
		fail(w, http.StatusBadRequest, "invalid selection")
	case !current():
		sendJSON(w, http.StatusConflict, map[string]any{"error": review.ErrStale.Error(), "usage": result.Usage, "requested": true})
	case err != nil:
		sendJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "usage": result.Usage, "requested": true})
	default:
		sendJSON(w, http.StatusOK, map[string]any{"answer": redactedLine(result.Answer, 800), "usage": result.Usage})
	}
}
