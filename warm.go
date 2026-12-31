package main

import (
	"context"
	"time"

	"github.com/lvdousha26/diffrail/internal/edit"
	"github.com/lvdousha26/diffrail/internal/review"
)

const (
	warmLifetime = 3 * time.Second
	warmContext  = 3 // Default number of context lines in the viewer.
)

// A single-use head start for a desktop launch. The view lock protects
// the snapshot and claim; closing ready publishes the optional patch.
type warmSnapshot struct {
	at      time.Time
	first   review.File
	claimed bool
	ready   chan struct{}
	version string
	data    string
}

// Overlap the first Git scan with WebView startup. Imported snapshots
// already have their file list and patch text in memory.
func (a *app) warmStart(ctx context.Context) {
	if a.repo.Kind != "" {
		return
	}
	v := a.views["all"]
	v.mu.Lock()
	if v.tag != "" || ctx.Err() != nil {
		v.mu.Unlock()
		return
	}
	scan, stopScan := context.WithTimeout(ctx, apiTimeout)
	_, _, err := v.refreshLocked(scan, a, "all", true)
	stopScan()
	if err != nil {
		v.mu.Unlock()
		return
	}
	w := &warmSnapshot{at: time.Now(), ready: make(chan struct{})}
	for _, file := range v.files {
		if w.first.Path == "" || file.Path < w.first.Path {
			w.first = file
		}
	}
	v.warm = w
	v.mu.Unlock()

	// Only speculate on one ordinary, small tracked file. Never hold
	// the list lock while getting the patch. Failures use the normal path.
	defer close(w.ready)
	f := w.first
	if (f.Status != "M" && f.Status != "A") || !f.CanSummarize() || f.Added+f.Deleted > 1024 {
		return
	}
	doc, err := edit.Read(a.repo.Dir, f.Path)
	if err != nil || len(doc.Text) > 256<<10 || !a.repo.Current(f) {
		return
	}
	ctx, cancel := context.WithDeadline(ctx, w.at.Add(warmLifetime))
	defer cancel()
	data, err := a.repo.Patch(ctx, "all", f, warmContext)
	if err == nil && len(data) <= 64<<10 {
		w.version, w.data = doc.Version, data
	}
}

func (v *view) initialList(ctx context.Context, a *app, mode string, force bool) (string, []byte, error) {
	arrival := time.Now()
	v.mu.Lock()
	defer v.mu.Unlock()
	w := v.warm
	v.warm = nil
	if w == nil || w.claimed || time.Since(w.at) > warmLifetime {
		return v.refreshLocked(ctx, a, mode, force)
	}
	// A request that waited for this scan already shares its work. For
	// a completed scan, check status again to catch a moved HEAD, index
	// changes or new files, skipping diff and content reads if unchanged.
	if arrival.After(w.at) {
		before := v.tag
		tag, body, err := v.refreshLocked(ctx, a, mode, false)
		if err != nil || tag != before {
			return tag, body, err
		}
	}
	w.claimed = true
	v.warm = w
	return v.tag, v.body, nil
}

func (w *warmSnapshot) patch(ctx context.Context, repo *review.Repo, f review.File, q fileRequest) (string, error) {
	if w != nil && q.Mode == "all" && q.Context == warmContext &&
		f.Path == w.first.Path && f.Revision == w.first.Revision && time.Since(w.at) <= warmLifetime {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-w.ready:
		}
		if w.version != "" {
			// A writer can preserve both file size and mtime. A content
			// mismatch triggers the same forced refresh as a stale patch.
			doc, err := edit.Read(repo.Dir, f.Path)
			if err != nil || doc.Version != w.version {
				return "", review.ErrStale
			}
			return w.data, nil
		}
	}
	return repo.Patch(ctx, q.Mode, f, q.Context)
}
