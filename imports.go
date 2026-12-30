package main

import (
	"crypto/rand"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lvdousha26/diffrail/internal/intake"
	"github.com/lvdousha26/diffrail/internal/review"
	"github.com/lvdousha26/diffrail/internal/unified"
)

const (
	sourceHeader   = "X-Diffrail-View"
	sourceLifetime = 2 * time.Hour
	claimTimeout   = 90 * time.Second
	maxImports     = 4
)

// Browser selections get separate read-only routes, files, credentials and
// semantic trees. Another tab keeps its original worktree and any draft.
type sources struct {
	root    *app
	mu      sync.Mutex
	imports map[string]*opened
	loading chan struct{}
}

type opened struct {
	app       *app
	last      time.Time
	timer     *time.Timer
	unclaimed bool
	previous  string
}

func newSources(root *app) *sources {
	return &sources{root: root, imports: make(map[string]*opened), loading: make(chan struct{}, 1)}
}

func (s *sources) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		s.root.routes.ServeHTTP(w, r)
		return
	}
	id := r.Header.Get(sourceHeader)
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/open":
		s.open(w, r, id)
		return
	case r.Method == "POST" && r.URL.Path == "/api/close":
		s.mu.Lock()
		s.remove(id)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	a := s.root
	if id != "" {
		s.mu.Lock()
		entry := s.imports[id]
		if entry != nil {
			// Only retire the old view after the browser receives the new
			// ID. An aborted upload can race with a successful HTTP response.
			if entry.unclaimed {
				s.remove(entry.previous)
				entry.previous, entry.unclaimed = "", false
			}
			entry.last = time.Now()
		}
		s.mu.Unlock()
		if entry == nil {
			fail(w, http.StatusGone, "source expired")
			return
		}
		a = entry.app
	}
	a.routes.ServeHTTP(w, r)
}

func (s *sources) remove(id string) {
	if entry := s.imports[id]; entry != nil {
		delete(s.imports, id)
		entry.timer.Stop()
		ss := &entry.app.sessions
		ss.mu.Lock()
		ss.closed = true
		for key := range ss.entries {
			ss.remove(key)
		}
		ss.mu.Unlock()
	}
}

func (s *sources) expire(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.imports[id]; entry != nil {
		lifetime := sourceLifetime
		if entry.unclaimed {
			lifetime = claimTimeout
		}
		if left := lifetime - time.Since(entry.last); left > 0 {
			entry.timer.Reset(left)
			return
		}
		s.remove(id)
	}
}

func (s *sources) open(w http.ResponseWriter, r *http.Request, previous string) {
	select {
	case s.loading <- struct{}{}:
		defer func() { <-s.loading }()
	default:
		fail(w, http.StatusTooManyRequests, "another source is opening")
		return
	}
	s.mu.Lock()
	old := s.imports[previous]
	limit := maxImports
	if old != nil && !old.unclaimed {
		limit++
	}
	// A response canceled just before it reached the tab has no owner.
	// Reclaim the oldest unused view before rejecting another selection.
	if len(s.imports) >= limit {
		var oldest string
		for id, entry := range s.imports {
			if id != previous && entry.unclaimed && (oldest == "" || entry.last.Before(s.imports[oldest].last)) {
				oldest = id
			}
		}
		s.remove(oldest)
	}
	full := len(s.imports) >= limit
	s.mu.Unlock()
	if full {
		fail(w, http.StatusTooManyRequests, "too many open sources")
		return
	}
	repo, err := importSource(w, r)
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) || errors.Is(err, unified.ErrTooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, unified.ErrTooLarge.Error())
		} else if errors.Is(err, unified.ErrInvalid) {
			fail(w, http.StatusUnprocessableEntity, unified.ErrInvalid.Error())
		} else {
			fail(w, http.StatusUnprocessableEntity, err.Error())
		}
		return
	}
	if r.Context().Err() != nil {
		return
	}
	entry := &opened{app: newApp(repo, true), last: time.Now(), previous: previous, unclaimed: true}
	id := rand.Text()
	s.mu.Lock()
	s.imports[id] = entry
	entry.timer = time.AfterFunc(claimTimeout, func() { s.expire(id) })
	s.mu.Unlock()
	sendJSON(w, http.StatusOK, map[string]string{"id": id})
}

// The manifest is followed by one file part for each path, in order.
// Multipart filenames are ignored. Read parts incrementally, without the
// temporary disk files that ParseMultipartForm may otherwise create.
type selection struct {
	Name    string   `json:"name"`
	Folder  bool     `json:"folder"`
	Paths   []string `json:"paths"`
	Skipped int      `json:"skipped"`
}

func importSource(w http.ResponseWriter, r *http.Request) (*review.Repo, error) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, intake.ErrInput
	}
	if media == "application/json" {
		var q struct {
			URL string `json:"url"`
		}
		if err := readJSON(http.MaxBytesReader(w, r.Body, 8192), &q); err != nil {
			return nil, intake.ErrInput
		}
		return intake.Pull(r.Context(), q.URL)
	}
	if media != "multipart/form-data" {
		return nil, intake.ErrInput
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*unified.MaxBytes+8<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, intake.ErrInput
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "manifest" {
		return nil, intake.ErrInput
	}
	var sets []selection
	if err := readJSON(http.MaxBytesReader(w, part, 2<<20), &sets); err != nil || len(sets) < 1 || len(sets) > 2 {
		return nil, intake.ErrInput
	}
	inputs := make([]intake.Input, len(sets))
	for i, set := range sets {
		if len(set.Paths) > unified.MaxFiles {
			return nil, unified.ErrTooLarge
		}
		inputs[i] = intake.Input{Name: set.Name, Folder: set.Folder, Skipped: set.Skipped}
		remaining := unified.MaxBytes
		for _, name := range set.Paths {
			part, err := reader.NextPart()
			if err != nil || part.FormName() != "data" {
				return nil, intake.ErrInput
			}
			data, err := io.ReadAll(io.LimitReader(part, int64(remaining)+1))
			if err != nil {
				return nil, intake.ErrInput
			}
			remaining -= len(data)
			if remaining < 0 {
				return nil, unified.ErrTooLarge
			}
			inputs[i].Files = append(inputs[i].Files, intake.Entry{Path: name, Data: data})
		}
	}
	if _, err := reader.NextPart(); err != io.EOF {
		return nil, intake.ErrInput
	}
	return intake.Open(r.Context(), inputs...)
}
