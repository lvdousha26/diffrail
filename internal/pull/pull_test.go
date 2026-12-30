package pull

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	pr    = "https://github.com/Dev-Team/test.repo_1/pull/7"
	api   = "https://api.github.com/repos/Dev-Team/test.repo_1/pulls/7"
	stats = `{"changed_files":1,"additions":1,"deletions":1}`
	diff  = "diff --git a/code b/code\nindex 1234567..89abcde 100644\n--- a/code\n+++ b/code\n@@ -1 +1 @@\n-old\n+new\n"
	bin   = "diff --git a/logo.png b/logo.png\nindex 1234567..89abcde 100644\nBinary files a/logo.png and b/logo.png differ\n"
)

func TestTarget(t *testing.T) {
	for _, raw := range []string{pr, pr + "/", pr + "/files", pr + "/files/?w=1#discussion_r7", " " + pr + "#diff-abc "} {
		if got, title, err := target(raw); err != nil || got != api || title != "Dev-Team/test.repo_1#7" {
			t.Fatalf("target(%q) = %q %q %v", raw, got, title, err)
		}
	}
	if _, _, err := target("https://github.com/a/.github/pull/12"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"", api, "http://github.com/a/b/pull/1", "https://example.com/a/b/pull/1",
		"https://github.com@127.0.0.1/a/b/pull/1", "https://user:pass@github.com/a/b/pull/1",
		"https://github.com.example/a/b/pull/1", "https://github.com:443/a/b/pull/1",
		"https://github.com/a/./pull/1", "https://github.com/a/../pull/1", "https://github.com/a/b.git/pull/1",
		"https://github.com/a/b%2fc/pull/1", "https://github.com/a/%2e%2e/pull/1",
		"https://github.com/a/b/issues/1", "https://github.com/a/b/pull/0", "https://github.com/a/b/pull/-3",
		pr + "/commits", pr + ".diff", pr + "\\extra", pr + "\n", pr + "?x=" + strings.Repeat("a", 4096),
	} {
		if got, title, err := target(raw); err != ErrURL || got != "" || title != "" {
			t.Fatalf("unexpected target for %q", raw)
		}
	}
	if files, title, err := Fetch(t.Context(), "no link"); err != ErrURL || files != nil || title != "" {
		t.Fatalf("invalid URL gave %q %v", title, err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Intercept the exact production request after URL construction. No test
// enables redirect following or allows a configurable host in production.
func server(t *testing.T, handler http.HandlerFunc) http.RoundTripper {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	dst, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != api || r.Host != "api.github.com" || r.Body != nil ||
			r.Header.Get("User-Agent") != "Diffrail" || r.Header.Get("X-GitHub-Api-Version") != "2026-03-10" {
			t.Error("unexpected request target or headers")
		}
		for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization", "Referer"} {
			if r.Header.Get(name) != "" {
				t.Errorf("unexpected %s", name)
			}
		}
		req := r.Clone(r.Context())
		req.URL.Scheme, req.URL.Host = dst.Scheme, dst.Host
		return s.Client().Transport.RoundTrip(req)
	})
}

func TestFetchClosedPR(t *testing.T) {
	t.Setenv("GH_TOKEN", "do-not-send")
	t.Setenv("GITHUB_TOKEN", "do-not-send")
	var calls atomic.Int32
	rt := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			if r.Header.Get("Accept") != "application/vnd.github+json" {
				t.Error("expected metadata first")
			}
			w.Header().Set("Set-Cookie", "example=hidden")
			fmt.Fprint(w, `{"state":"closed","merged":true,"title":"ignored","diff_url":"http://localhost/ignored","changed_files":2,"additions":1,"deletions":1}`)
		case 2:
			if r.Header.Get("Accept") != "application/vnd.github.diff" {
				t.Error("expected raw diff")
			}
			fmt.Fprint(w, diff+bin)
		default:
			t.Error("extra request")
		}
	})
	files, title, err := fetch(t.Context(), pr+"/files?token=discard#ignored", rt)
	if err != nil || len(files) != 2 || title != "Dev-Team/test.repo_1#7" || calls.Load() != 2 {
		t.Fatalf("got %d files, %q, %v", len(files), title, err)
	}
	if files[0].Path != "code" || files[0].Added != 1 || files[0].Deleted != 1 || files[1].Path != "logo.png" || !files[1].Binary {
		t.Fatalf("unexpected files %+v", files)
	}
}

func TestBinaryOnly(t *testing.T) {
	rt := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "application/vnd.github+json" {
			fmt.Fprint(w, `{"state":"open","changed_files":1,"additions":0,"deletions":0}`)
			return
		}
		fmt.Fprint(w, bin)
	})
	files, _, err := fetch(t.Context(), pr, rt)
	if err != nil || len(files) != 1 || !files[0].Binary || len(files[0].Changes) != 0 {
		t.Fatalf("unexpected binary-only results: %+v %v", files, err)
	}
}

func TestIncomplete(t *testing.T) {
	for _, tc := range []struct {
		name, meta, patch string
		want              error
	}{
		{"missing counters", `{"changed_files":1}`, "", ErrIncomplete},
		{"null counter", `{"changed_files":1,"additions":0,"deletions":null}`, "", ErrIncomplete},
		{"negative", `{"changed_files":1,"additions":-1,"deletions":1}`, "", ErrIncomplete},
		{"truncated", `{"changed_files":1,"additions":1,"deletions":1,"truncated":true}`, "", ErrIncomplete},
		{"empty", `{"changed_files":0,"additions":0,"deletions":0}`, "", ErrEmpty},
		{"inconsistent", `{"changed_files":0,"additions":1,"deletions":0}`, "", ErrIncomplete},
		{"too many files", `{"changed_files":10001,"additions":1,"deletions":1}`, "", ErrTooLarge},
		{"too many lines", `{"changed_files":2,"additions":500000,"deletions":1}`, "", ErrTooLarge},
		{"extra file", stats, diff + bin, ErrIncomplete},
		{"file omitted", `{"changed_files":2,"additions":1,"deletions":1}`, diff, ErrIncomplete},
		{"additions omitted", `{"changed_files":1,"additions":2,"deletions":1}`, diff, ErrIncomplete},
		{"deletions omitted", `{"changed_files":1,"additions":1,"deletions":2}`, diff, ErrIncomplete},
		{"missing patch", stats, "", ErrIncomplete},
		{"not a patch", stats, "<html>private details</html>\n", ErrIncomplete},
		{"cut midline", stats, strings.TrimSuffix(diff, "\n"), ErrIncomplete},
		{"cut hunk", stats, strings.TrimSuffix(diff, "+new\n"), ErrIncomplete},
		{"too many patch lines", stats, diff + strings.Repeat("\n", 500000), ErrTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := server(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept") == "application/vnd.github+json" {
					fmt.Fprint(w, tc.meta)
				} else {
					fmt.Fprint(w, tc.patch)
				}
			})
			files, title, err := fetch(t.Context(), pr, rt)
			if err != tc.want || title != "" || files != nil {
				t.Fatalf("got %d files, %q, %v", len(files), title, err)
			}
		})
	}
}

func TestHTTPFailures(t *testing.T) {
	for status, want := range map[int]error{
		204: ErrIncomplete, 206: ErrIncomplete, 302: ErrUnavailable, 307: ErrUnavailable, 401: ErrNotFound,
		403: ErrRateLimit, 404: ErrNotFound, 406: ErrTooLarge, 410: ErrNotFound, 413: ErrTooLarge,
		422: ErrUnavailable, 429: ErrRateLimit, 503: ErrUnavailable,
	} {
		var calls atomic.Int32
		rt := server(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Location", "http://127.0.0.1/hidden")
			w.WriteHeader(status)
			io.WriteString(w, "private error details")
		})
		if _, _, err := fetch(t.Context(), pr, rt); err != want || calls.Load() != 1 {
			t.Errorf("status %d gave %v in %d requests", status, err, calls.Load())
		}
	}
}

func TestDiffTransport(t *testing.T) {
	for _, tc := range []struct {
		header, value string
		want          error
	}{
		{"Content-Range", "bytes 0-99/512", ErrIncomplete},
		{"Content-Length", fmt.Sprint(maxPatch + 1), ErrTooLarge},
	} {
		rt := server(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept") == "application/vnd.github+json" {
				fmt.Fprint(w, stats)
				return
			}
			w.Header().Set(tc.header, tc.value)
			fmt.Fprint(w, diff)
		})
		if files, title, err := fetch(t.Context(), pr, rt); err != tc.want || files != nil || title != "" {
			t.Errorf("%s yielded %d files, %q, %v", tc.header, len(files), title, err)
		}
	}
}

func TestBoundsAndCancellation(t *testing.T) {
	rt := roundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("private network details")
	})
	if _, _, err := fetch(t.Context(), pr, rt); err != ErrUnavailable {
		t.Fatalf("transport error escaped: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := fetch(ctx, pr, rt); err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
	expired, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	if _, _, err := fetch(expired, pr, rt); err != context.DeadlineExceeded {
		t.Fatalf("deadline: %v", err)
	}
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	interrupted := roundTrip(func(*http.Request) (*http.Response, error) {
		interrupt()
		return nil, errors.New("private network details")
	})
	if _, _, err := fetch(ctx, pr, interrupted); err != context.Canceled {
		t.Fatalf("cancel during request: %v", err)
	}
	for _, length := range []int64{-1, maxMetadata + 1} {
		rt := roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, ContentLength: length, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", maxMetadata+1)))}, nil
		})
		if _, _, err := fetch(t.Context(), pr, rt); err != ErrTooLarge {
			t.Fatalf("length %d: %v", length, err)
		}
	}
	short := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		io.WriteString(w, stats)
	})
	if _, _, err := fetch(t.Context(), pr, short); err != ErrIncomplete {
		t.Fatalf("short read: %v", err)
	}
}
