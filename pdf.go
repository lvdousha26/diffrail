package main

import (
	"errors"
	"net/http"

	"github.com/lvdousha26/diffrail/internal/document"
	"github.com/lvdousha26/diffrail/internal/review"
)

type pdfRequest struct {
	Mode     string `json:"mode"`
	Path     string `json:"path"`
	Revision string `json:"revision"`
	Page     int    `json:"page"`
	Line     int    `json:"line"`
}

func (a *app) pdfPage(w http.ResponseWriter, r *http.Request) {
	var q pdfRequest
	if !decodeRequest(w, r, 64<<10, &q) {
		return
	}
	v := a.views[q.Mode]
	if v == nil || q.Path == "" || q.Page < 0 || q.Line < 0 || (q.Page == 0) == (q.Line == 0) {
		fail(w, http.StatusBadRequest, document.ErrPage.Error())
		return
	}
	v.mu.Lock()
	f, ok := v.files[q.Path]
	v.mu.Unlock()
	if !ok || q.Revision == "" || q.Revision != f.Revision {
		fail(w, http.StatusConflict, review.ErrStale.Error())
		return
	}
	if q.Line > 0 {
		q.Page = a.repo.PDFPageForLine(q.Line)
	}
	page, err := a.repo.PDFPage(r.Context(), q.Page)
	switch {
	case errors.Is(err, document.ErrPage):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, document.ErrPreviewUnavailable):
		fail(w, http.StatusUnprocessableEntity, err.Error())
	case err != nil:
		fail(w, http.StatusUnprocessableEntity, "Cannot render this PDF page.")
	default:
		sendJSON(w, http.StatusOK, page)
	}
}
