package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/edit"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/review"
)

//go:embed web
var assets embed.FS

const apiTimeout = 55 * time.Second

type app struct {
	repo     *review.Repo
	readOnly bool
	views    map[string]*view
	sessions summarySessions
	routes   *http.ServeMux
}

// Each comparison keeps its own immutable snapshot. Only paths from that
// snapshot can reach Git and the editor. Client-supplied Git flags, revisions
// and rename sources are never passed to a command.
type view struct {
	mu     sync.Mutex
	probe  string
	tag    string
	seq    int
	body   []byte
	files  map[string]review.File
	branch string
	head   string
	notice commitNotice
	warm   *warmSnapshot
}

// Keep the transition with the snapshot. A tab displays it only if it
// actually saw Previous, so refreshes and opening a new tab cannot replay it.
type commitNotice struct {
	Previous  string   `json:"previous,omitempty"`
	Committed []string `json:"committed,omitempty"`
}

func (v *view) commits(ctx context.Context, repo *review.Repo, next review.Snapshot) commitNotice {
	if v.tag == "" || v.branch != next.Branch || next.Branch == "" || next.Branch == "(detached)" {
		return commitNotice{}
	}
	if next.Head == v.head {
		return v.notice
	}
	if next.Head == "" || len(v.files) == 0 {
		return commitNotice{}
	}
	paths := make([]string, 0, len(v.files))
	for _, f := range v.files {
		paths = append(paths, f.Path)
		if f.OldPath != "" {
			paths = append(paths, f.OldPath)
		}
	}
	slices.Sort(paths)
	// The notice is optional. A slow history lookup must not break live review.
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	changed, err := repo.Committed(ctx, v.head, next.Head, paths)
	if err != nil || len(changed) == 0 {
		return commitNotice{}
	}
	return commitNotice{Previous: v.head, Committed: changed}
}

func newApp(repo *review.Repo, readOnly bool) *app {
	mux := http.NewServeMux()
	a := &app{repo: repo, readOnly: readOnly || repo.Kind != "", routes: mux, views: map[string]*view{"all": {}}}
	if repo.Kind == "" {
		a.views["staged"], a.views["unstaged"] = &view{}, &view{}
	}
	mux.HandleFunc("GET /api/files", a.files)
	mux.HandleFunc("POST /api/patch", a.file)
	mux.HandleFunc("POST /api/lines", a.file)
	mux.HandleFunc("POST /api/pdf/page", a.pdfPage)
	mux.HandleFunc("POST /api/read", a.file)
	mux.HandleFunc("POST /api/save", a.file)
	mux.HandleFunc("POST /api/ai/profile", modelProfile)
	mux.HandleFunc("POST /api/ai/start", a.startSummary)
	mux.HandleFunc("POST /api/ai/restore", a.restoreTopics)
	mux.HandleFunc("POST /api/ai/plan", a.summary)
	mux.HandleFunc("POST /api/ai/step", a.summary)
	mux.HandleFunc("POST /api/ai/summarize", a.summary)
	mux.HandleFunc("POST /api/ai/source", a.summary)
	mux.HandleFunc("POST /api/ai/ask", a.ask)
	mux.HandleFunc("POST /api/ai/explain", a.explain)
	mux.HandleFunc("POST /api/ai/figure", a.readFigure)
	mux.HandleFunc("POST /api/ai/risks", a.risks)
	mux.HandleFunc("POST /api/ai/forget", a.summary)
	mux.HandleFunc("POST /api/ai/cache/clear", clearCache)
	return a
}

// Assets can load while a desktop instance is opening its first source.
// The same host, origin and session checks guard both startup and reloads.
func localHandler(host, token string, api http.Handler) http.Handler {
	static := http.NewServeMux()
	static.HandleFunc("GET /{$}", asset)
	static.HandleFunc("GET /{asset}", asset)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-store")
		origin := r.Header.Get("Origin")
		if r.Host != host || (origin != "" && origin != "http://"+host) {
			fail(w, http.StatusForbidden, "unexpected host or origin")
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			static.ServeHTTP(w, r)
			return
		}
		got := r.Header.Get("Authorization")
		if subtle.ConstantTimeCompare([]byte(got), []byte("Bearer "+token)) != 1 {
			fail(w, http.StatusUnauthorized, "open the full link printed by Diffrail")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
		defer cancel()
		api.ServeHTTP(w, r.WithContext(ctx))
	})
}

func asset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("asset")
	if name == "" {
		name = "index.html"
	}
	// Avoid relying on the host's registry for .mjs MIME types on Windows.
	mimeType := map[string]string{
		".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8",
		".mjs": "text/javascript; charset=utf-8", ".svg": "image/svg+xml",
	}[path.Ext(name)]
	if mimeType == "" || name != path.Base(name) {
		http.NotFound(w, r)
		return
	}
	body, err := assets.ReadFile("web/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	_, _ = w.Write(body)
}

func (a *app) files(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	mode := query.Get("mode")
	v := a.views[mode]
	if v == nil {
		fail(w, http.StatusBadRequest, "invalid comparison")
		return
	}
	load := v.refresh
	if mode == "all" && query.Get("initial") == "1" {
		load = v.initialList
	}
	tag, body, err := load(r.Context(), a, mode, query.Get("force") == "1")
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("ETag", tag)
	if tag == r.Header.Get("If-None-Match") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// This hint only controls panel layout. The saved profile and the
	// automatic request both have to verify the actual permission.
	if query.Get("initial") == "1" && startupEnabled() {
		w.Header().Set("X-Diffrail-Startup", "1")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(body)
}

func (v *view) refresh(ctx context.Context, a *app, mode string, force bool) (string, []byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.warm = nil
	return v.refreshLocked(ctx, a, mode, force)
}

func (v *view) refreshLocked(ctx context.Context, a *app, mode string, force bool) (string, []byte, error) {
	previous := v.probe
	if force {
		previous = ""
	}
	snapshot, probe, err := a.repo.Refresh(ctx, mode, previous)
	if err != nil {
		return "", nil, err
	}
	if previous == probe {
		return v.tag, v.body, nil
	}
	notice := v.commits(ctx, a.repo, snapshot)
	name := a.repo.Dir
	if a.repo.Kind == "" {
		name = filepath.Base(name)
	}
	body, err := json.Marshal(struct {
		review.Snapshot
		commitNotice
		Name     string `json:"name"`
		ReadOnly bool   `json:"readOnly"`
	}{snapshot, notice, name, a.readOnly})
	if err != nil {
		return "", nil, err
	}
	// Worktree writes outside the index do not affect a staged comparison.
	if (v.probe == probe || mode == "staged") && bytes.Equal(body, v.body) {
		v.probe = probe
		return v.tag, v.body, nil
	}
	v.files = make(map[string]review.File, len(snapshot.Files))
	for _, f := range snapshot.Files {
		v.files[f.Path] = f
	}
	v.probe, v.body = probe, body
	v.branch, v.head, v.notice = snapshot.Branch, snapshot.Head, notice
	v.seq++
	v.tag = fmt.Sprintf(`"%s-%d"`, mode, v.seq)
	return v.tag, v.body, nil
}

type fileRequest struct {
	Mode     string  `json:"mode"`
	Path     string  `json:"path"`
	Revision string  `json:"revision"`
	Context  int     `json:"context"`
	Page     int     `json:"page"`
	Version  string  `json:"version"`
	Text     *string `json:"text"`
}

func decodeRequest(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "expected JSON")
		return false
	}
	if readJSON(http.MaxBytesReader(w, r.Body, limit), dst) != nil {
		fail(w, http.StatusBadRequest, "invalid JSON request")
		return false
	}
	return true
}

func readJSON(body io.Reader, dst any) error {
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data after JSON")
	}
	return nil
}

func (a *app) file(w http.ResponseWriter, r *http.Request) {
	patch := r.URL.Path == "/api/patch"
	lines := r.URL.Path == "/api/lines"
	save := r.URL.Path == "/api/save"
	var limit int64 = 64 << 10
	if save {
		limit = 13 << 20 // 2 MiB text, JSON escapes and metadata
	}
	var q fileRequest
	if !decodeRequest(w, r, limit, &q) {
		return
	}
	if q.Path == "" || a.views[q.Mode] == nil {
		fail(w, http.StatusBadRequest, "invalid file request")
		return
	}
	if !patch && !lines && (a.readOnly || q.Mode == "staged") {
		fail(w, http.StatusForbidden, "read-only comparison")
		return
	}
	v := a.views[q.Mode]
	v.mu.Lock()
	f, ok := v.files[q.Path]
	var warm *warmSnapshot
	if patch && v.warm != nil && v.warm.claimed {
		warm, v.warm = v.warm, nil
	}
	v.mu.Unlock()
	if !ok || q.Revision == "" || q.Revision != f.Revision {
		fail(w, http.StatusConflict, "the change list has moved on")
		return
	}
	if patch {
		a.patch(w, r, f, q, warm)
		return
	}
	if lines {
		page, err := outline.Source(r.Context(), a.repo, q.Mode, outline.Scope{Files: []review.File{f}}, 0, q.Page)
		if err != nil {
			summaryError(w, err)
			return
		}
		sendJSON(w, http.StatusOK, page)
		return
	}
	if f.Status == "D" || f.Binary {
		fail(w, http.StatusUnprocessableEntity, "this change cannot be edited")
		return
	}

	var doc edit.Document
	var err error
	if save {
		if q.Text == nil || q.Version == "" {
			fail(w, http.StatusBadRequest, "missing document or version")
			return
		}
		doc, err = edit.Save(a.repo.Dir, f.Path, q.Version, *q.Text)
	} else {
		doc, err = edit.Read(a.repo.Dir, f.Path)
		if err == nil && !a.repo.Current(f) {
			err = edit.ErrConflict
		}
	}
	var pathErr *os.PathError
	switch {
	case errors.Is(err, edit.ErrConflict):
		fail(w, http.StatusConflict, "file changed on disk")
	case errors.As(err, &pathErr):
		fail(w, http.StatusUnprocessableEntity, "Failed to access this file.")
	case err != nil:
		fail(w, http.StatusUnprocessableEntity, err.Error())
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(doc)
	}
}

func (a *app) patch(w http.ResponseWriter, r *http.Request, f review.File, q fileRequest, warm *warmSnapshot) {
	if q.Context < 0 || q.Context > 100 {
		fail(w, http.StatusBadRequest, "invalid context count")
		return
	}
	if q.Mode != "staged" && !a.repo.Current(f) {
		fail(w, http.StatusConflict, review.ErrStale.Error())
		return
	}
	data, err := warm.patch(r.Context(), a.repo, f, q)
	switch {
	case errors.Is(err, review.ErrStale) || q.Mode != "staged" && !a.repo.Current(f):
		fail(w, http.StatusConflict, review.ErrStale.Error())
	case errors.Is(err, review.ErrTooLarge):
		fail(w, http.StatusRequestEntityTooLarge, "patch exceeds the preview limit")
	case err != nil:
		fail(w, http.StatusInternalServerError, err.Error())
	case !utf8.ValidString(data):
		fail(w, http.StatusUnprocessableEntity, "patch is not UTF-8")
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, data)
	}
}

func fail(w http.ResponseWriter, code int, message string) {
	sendJSON(w, code, map[string]string{"error": message})
}

func sendJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
