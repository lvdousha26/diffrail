// Package pull imports public GitHub pull requests without GitHub credentials.
package pull

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/lvdousha26/diffrail/internal/unified"
)

const (
	maxMetadata = 1 << 20
	maxPatch    = 16 << 20
)

var (
	ErrURL         = errors.New("invalid GitHub pull request URL")
	ErrNotFound    = errors.New("public GitHub pull request not found")
	ErrRateLimit   = errors.New("GitHub rate limit reached")
	ErrTooLarge    = errors.New("GitHub pull request diff too large")
	ErrIncomplete  = errors.New("GitHub pull request diff incomplete")
	ErrEmpty       = errors.New("GitHub pull request has no changes")
	ErrUnavailable = errors.New("GitHub unavailable")
)

var link = regexp.MustCompile(`^https://github\.com/([a-zA-Z0-9](?:[a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?)/([a-zA-Z0-9_.-]{1,100})/pull/([1-9][0-9]{0,9})(?:/files)?/?$`)

func target(raw string) (api, title string, err error) {
	if len(raw) > 4096 || strings.ContainsAny(raw, "\r\n\t\\\x00") {
		return "", "", ErrURL
	}
	raw = strings.TrimSpace(raw)
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	m := link.FindStringSubmatch(raw)
	if m == nil || m[2] == "." || m[2] == ".." || strings.HasSuffix(strings.ToLower(m[2]), ".git") {
		return "", "", ErrURL
	}
	// Rebuild from allowlisted components. Never follow a pasted URL, a
	// diff_url from JSON, or any query parameters in the original link.
	repo := m[1] + "/" + m[2]
	return "https://api.github.com/repos/" + repo + "/pulls/" + m[3], repo + "#" + m[3], nil
}

var transport = &http.Transport{
	Proxy:                  http.ProxyFromEnvironment,
	IdleConnTimeout:        30 * time.Second,
	MaxResponseHeaderBytes: 64 << 10,
}

// Fetch reads an open, closed or merged public PR. The title is a local
// owner/repo#number label. A failed import never returns partial files.
func Fetch(ctx context.Context, rawURL string) ([]unified.File, string, error) {
	return fetch(ctx, rawURL, transport)
}

func fetch(ctx context.Context, rawURL string, rt http.RoundTripper) ([]unified.File, string, error) {
	api, title, err := target(rawURL)
	if err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	client := &http.Client{
		Transport:     rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	data, err := get(ctx, client, api, "application/vnd.github+json", maxMetadata)
	if err != nil {
		return nil, "", err
	}
	// Missing statistics are not the same as zero additions/deletions for
	// binary files and pure renames. Do not treat an omission as coverage.
	var stats struct {
		Files     *int `json:"changed_files"`
		Added     *int `json:"additions"`
		Deleted   *int `json:"deletions"`
		Truncated bool `json:"truncated"`
	}
	if json.Unmarshal(data, &stats) != nil || stats.Truncated || stats.Files == nil || stats.Added == nil || stats.Deleted == nil ||
		*stats.Files < 0 || *stats.Added < 0 || *stats.Deleted < 0 {
		return nil, "", ErrIncomplete
	}
	if *stats.Files == 0 {
		if *stats.Added != 0 || *stats.Deleted != 0 {
			return nil, "", ErrIncomplete
		}
		return nil, "", ErrEmpty
	}
	if *stats.Files > unified.MaxFiles || *stats.Added > unified.MaxLines || *stats.Deleted > unified.MaxLines-*stats.Added {
		return nil, "", ErrTooLarge
	}
	patch, err := get(ctx, client, api, "application/vnd.github.diff", maxPatch)
	if err != nil {
		return nil, "", err
	}
	if !bytes.HasPrefix(patch, []byte("diff --git ")) || patch[len(patch)-1] != '\n' {
		return nil, "", ErrIncomplete
	}
	files, err := unified.Parse(patch)
	if errors.Is(err, unified.ErrTooLarge) {
		return nil, "", ErrTooLarge
	}
	if err != nil || len(files) != *stats.Files {
		return nil, "", ErrIncomplete
	}
	added, deleted := 0, 0
	for _, f := range files {
		added += f.Added
		deleted += f.Deleted
	}
	if added != *stats.Added || deleted != *stats.Deleted {
		return nil, "", ErrIncomplete
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return files, title, nil
}

func get(ctx context.Context, client *http.Client, api, accept string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return nil, ErrURL
	}
	req.Header.Set("User-Agent", "Diffrail")
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusUnauthorized, http.StatusGone:
		return nil, ErrNotFound
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, ErrRateLimit
	case http.StatusRequestEntityTooLarge, http.StatusNotAcceptable:
		return nil, ErrTooLarge
	case http.StatusPartialContent, http.StatusNoContent:
		return nil, ErrIncomplete
	case http.StatusOK:
	default:
		return nil, ErrUnavailable
	}
	if resp.Header.Get("Content-Range") != "" {
		return nil, ErrIncomplete
	}
	if resp.ContentLength > limit {
		return nil, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, ErrIncomplete
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}
