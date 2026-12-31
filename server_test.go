package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/edit"
	"github.com/lvdousha26/diffrail/internal/review"
)

const (
	testHost = "127.0.0.1:42123"
	testFile = "changed [1].txt"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	for _, env := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(env), "GIT_") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

// A tracked file has three different versions (HEAD, index, worktree).
// The other file is present and readable, but must never be in a snapshot.
func testRepo(t *testing.T) *review.Repo {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) { t.Helper(); runGit(t, dir, args...) }
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "--template=")
	git("config", "core.autocrlf", "false")
	write(testFile, "base\n")
	write("unchanged.txt", "untouched\n")
	git("add", ".")
	git("-c", "user.name=Diffrail", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	write(testFile, "staged\n")
	git("--literal-pathspecs", "add", testFile)
	write(testFile, "working\n")
	repo, err := openRepo(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

type testClient struct {
	handler http.Handler
	token   string
}

func client(repo *review.Repo, readOnly bool) testClient {
	token := rand.Text()
	return testClient{localHandler(testHost, token, newSources(newApp(repo, readOnly))), token}
}

func (c testClient) request(t *testing.T, method, target, body string) *http.Request {
	t.Helper()
	origin := "http://" + testHost
	r := httptest.NewRequestWithContext(t.Context(), method, origin+target, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+c.token)
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func (c testClient) send(t *testing.T, r *http.Request, want int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %s", r.Method, r.URL.Path, w.Code, want, w.Body)
	}
	return w
}

func (c testClient) post(t *testing.T, endpoint string, q fileRequest, want int) string {
	t.Helper()
	body, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	return c.send(t, c.request(t, "POST", "/api/"+endpoint, string(body)), want).Body.String()
}

func (c testClient) read(t *testing.T, q fileRequest) edit.Document {
	t.Helper()
	var doc edit.Document
	if err := json.Unmarshal([]byte(c.post(t, "read", q, 200)), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version == "" {
		t.Fatal("missing editor version")
	}
	return doc
}

func (c testClient) list(t *testing.T, mode string, readOnly bool) (fileRequest, string) {
	t.Helper()
	w := c.send(t, c.request(t, "GET", "/api/files?mode="+mode, ""), 200)
	var data struct {
		review.Snapshot
		ReadOnly bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	tag := w.Header().Get("ETag")
	if tag == "" || data.ReadOnly != readOnly || len(data.Files) != 1 ||
		data.Files[0].Path != testFile || data.Files[0].Revision == "" {
		t.Fatalf("unexpected %s snapshot: %s (ETag %q)", mode, w.Body, tag)
	}
	return fileRequest{Mode: mode, Path: testFile, Revision: data.Files[0].Revision, Context: 3}, tag
}

func TestAPIRequestValidation(t *testing.T) {
	c := client(&review.Repo{Dir: t.TempDir()}, false)
	// The initial HTML and ES modules load before the browser can supply
	// its session token. Even a read-only file list must require it.
	r := c.request(t, "GET", "/api/files?mode=all", "")
	r.Header.Del("Authorization")
	c.send(t, r, 401)
	for url, mime := range map[string]string{"/": "text/html", "/diff.mjs": "text/javascript"} {
		r := c.request(t, "GET", url, "")
		r.Header.Del("Authorization")
		w := c.send(t, r, 200)
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), mime) {
			t.Fatalf("unexpected asset headers for %s: %v", url, w.Header())
		}
	}
	for _, tc := range []struct {
		header, value string
		want          int
	}{
		{"Host", "other.invalid", 403},
		{"Origin", "https://other.invalid", 403},
		{"Origin", "null", 403},
		{"Authorization", "", 401},
		{"Authorization", "Bearer " + rand.Text(), 401},
		{"Content-Type", "text/plain", 415},
	} {
		r := c.request(t, "POST", "/api/save", `{}`)
		if tc.header == "Host" {
			r.Host = tc.value
		} else {
			r.Header.Set(tc.header, tc.value)
		}
		c.send(t, r, tc.want)
	}
	c.send(t, c.request(t, "GET", "/api/files?mode=invalid", ""), 400)
	c.send(t, c.request(t, "GET", "/api/save", ""), 405)
	for _, data := range []string{
		`{`, `{"mode":"all","path":"x"}{}`, `{"mode":"all","path":"x","unknown":1}`,
		`{"mode":"all","path":"` + strings.Repeat("x", 65<<10) + `"}`,
	} {
		c.send(t, c.request(t, "POST", "/api/patch", data), 400)
	}
}

func TestAPIComparisonsAndPermissions(t *testing.T) {
	repo := testRepo(t)
	for _, tc := range []struct {
		mode, old, next string
		readOnly        bool
	}{
		{"all", "base", "working", false},
		{"all", "base", "working", true},
		{"staged", "base", "staged", false},
		{"unstaged", "staged", "working", false},
	} {
		c := client(repo, tc.readOnly)
		q, _ := c.list(t, tc.mode, tc.readOnly)
		patch := c.post(t, "patch", q, 200)
		if !strings.Contains(patch, "\n-"+tc.old+"\n+"+tc.next+"\n") {
			t.Fatalf("unexpected %s patch: %s", tc.mode, patch)
		}
		if tc.readOnly || tc.mode == "staged" {
			c.post(t, "read", q, 403)
			c.post(t, "save", q, 403)
		} else {
			c.post(t, "read", q, 200)
		}
	}
}

func TestAPIEditAndRefresh(t *testing.T) {
	repo := testRepo(t)
	c := client(repo, false)
	q, tag := c.list(t, "all", false)
	poll := c.request(t, "GET", "/api/files?mode=all", "")
	poll.Header.Set("If-None-Match", tag)
	if w := c.send(t, poll, 304); w.Body.Len() != 0 {
		t.Fatal("unchanged poll returned a body")
	}
	for _, path := range []string{"unchanged.txt", ".git/config", "../outside"} {
		bad := q
		bad.Path = path
		for _, endpoint := range []string{"patch", "read", "save"} {
			c.post(t, endpoint, bad, 409)
		}
	}
	for _, n := range []int{-1, 101} {
		bad := q
		bad.Context = n
		c.post(t, "patch", bad, 400)
	}
	c.post(t, "save", q, 400)
	doc := c.read(t, q)
	if doc.Text != "working\n" {
		t.Fatalf("unexpected document: %+v", doc)
	}
	text := "edited\n"
	q.Version, q.Text = doc.Version, &text
	c.post(t, "save", q, 200)
	c.post(t, "save", q, 409) // old editor version, before the next poll
	next, nextTag := c.list(t, "all", false)
	if nextTag == tag || next.Revision == q.Revision || !strings.Contains(c.post(t, "patch", next, 200), "\n+edited\n") {
		t.Fatal("saving did not update the snapshot and patch")
	}
	c.post(t, "read", q, 409) // old snapshot after the poll
	updated := c.read(t, next)
	if updated.Text != text || updated.Version == doc.Version {
		t.Fatalf("unexpected updated document: %+v", updated)
	}
	path := filepath.Join(repo.Dir, testFile)
	if err := os.WriteFile(path, []byte("another writer\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Never return an intermediate version under the old list entry, even
	// when the UI has paused polling.
	c.post(t, "patch", next, 409)
	c.post(t, "read", next, 409)
	next.Version, next.Text = updated.Version, &text
	c.post(t, "save", next, 409)
	if got, err := os.ReadFile(path); err != nil || string(got) != "another writer\n" {
		t.Fatalf("external edit lost: %q, %v", got, err)
	}
}

func TestStaleIndex(t *testing.T) {
	repo := testRepo(t)
	c := client(repo, false)
	staged, _ := c.list(t, "staged", false)
	work, _ := c.list(t, "unstaged", false)
	// Change just the index. The on-disk file still has the same timestamp.
	runGit(t, repo.Dir, "--literal-pathspecs", "add", "--", testFile)
	c.post(t, "patch", staged, 409)
	c.post(t, "patch", work, 409)
}
