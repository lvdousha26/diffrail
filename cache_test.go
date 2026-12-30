package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Never exercise cache removal against the account running the tests.
func tempCache(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"LOCALAPPDATA", "HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, home)
	}
	base, err := os.UserCacheDir()
	rel, pathErr := filepath.Rel(home, base)
	if err != nil || pathErr != nil || !filepath.IsLocal(rel) {
		t.Fatal("test cache is not isolated")
	}
	return filepath.Join(base, cacheDir)
}

func TestPersistentReviews(t *testing.T) {
	cache := tempCache(t)
	repo := testRepo(t)
	var calls atomic.Int32
	c := mockAI(t, repo, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeGroups(w, `{"ids":[1],"title":"New value","impact":"Changes how a setting is interpreted."}`)
	})
	run := func(persist, every, hit bool, lang string) {
		t.Helper()
		// A new handler simulates a process restart with no session handles.
		c.testClient = client(repo, true)
		c.start["tag"] = c.send(t, c.request(t, "GET", "/api/files?mode=all", ""), 200).Header().Get("ETag")
		c.start["persist"], c.start["full"], c.start["lang"] = persist, every, lang
		start := calls.Load()
		id := c.call(t, "start", c.start, 200).Session
		defer c.call(t, "forget", map[string]any{"session": id}, 204)
		if every {
			p := c.plan(t, id)
			if (p.Reused == 1) != hit || (p.Estimate == 0) != hit || p.Total != 1 || calls.Load() != start {
				t.Fatalf("expected cache hit %t: %+v", hit, p)
			}
			done := c.step(t, id, p.Cursor, 0)
			if done.Phase != "done" || len(done.Groups) != 1 || done.Groups[0].Path != testFile {
				t.Fatalf("restored wrong source: %+v", done)
			}
		} else {
			r := c.call(t, "summarize", map[string]any{"session": id, "node": "root"}, 200)
			if r.Cached != hit || len(r.Groups) != 1 || r.Groups[0].Path != testFile {
				t.Fatalf("expected cache hit %t: %+v", hit, r)
			}
		}
		if !hit {
			start++
		}
		if calls.Load() != start {
			t.Fatal("unexpected model call count")
		}
	}
	run(false, false, false, "zh")
	run(false, true, false, "zh")
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatal("cache enabled by default")
	}
	for _, full := range []bool{false, true} {
		run(true, full, false, "zh")
		run(true, full, true, "zh")
		run(false, full, false, "zh")
		run(true, full, false, "en")
		c.start["model"] = "another-model"
		run(true, full, false, "zh")
		c.start["model"] = "test"
		run(true, full, true, "zh")
	}
	files, err := os.ReadDir(cache)
	if err != nil || len(files) != 6 {
		t.Fatalf("cache files: %d %v", len(files), err)
	}
	for _, f := range files {
		name := filepath.Join(cache, f.Name())
		data, err := os.ReadFile(name)
		if err != nil || !cacheName.MatchString(f.Name()) || !bytes.Contains(data, []byte("New value")) {
			t.Fatal("missing validated summary")
		}
		for _, s := range []string{c.key, testFile, repo.Dir, "working", c.start["baseUrl"].(string), "another-model"} {
			if bytes.Contains(data, []byte(s)) {
				t.Fatal("cache retained input or credentials")
			}
		}
		if err := os.WriteFile(name, []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run(true, true, false, "zh")
	run(true, false, false, "zh")
	run(true, true, true, "zh")
	if err := os.WriteFile(filepath.Join(repo.Dir, testFile), []byte("updated contents\n"), 0644); err != nil {
		t.Fatal(err)
	}
	run(true, true, false, "zh")
	run(true, false, false, "zh")
	run(true, true, true, "zh")
	c.call(t, "cache/clear", map[string]any{}, 400)
	c.call(t, "cache/clear", map[string]any{"all": true}, 204)
	if left, err := os.ReadDir(cache); err != nil || len(left) != 0 {
		t.Fatal("old cache still present")
	}
	run(true, true, false, "zh")
}

func TestDiskCacheBoundaries(t *testing.T) {
	dir := tempCache(t)
	owner, cancel := context.WithCancel(t.Context())
	c := &topicCache{owner: owner, source: fingerprint("a"), namespace: "model", generation: cacheGeneration.Load()}
	value := []byte("example cached result")
	c.save(t.Context(), "one", value)
	if c.warning.Load() || !bytes.Equal(c.load("one", 100), value) {
		t.Fatal("write failed")
	}
	other := &topicCache{owner: t.Context(), source: fingerprint("b"), namespace: "model", generation: c.generation}
	if other.load("one", 100) != nil {
		t.Fatal("cache shared between sources")
	}
	if err := os.WriteFile(filepath.Join(dir, c.name("two")), append(cacheDigest(c.name("one"), value), value...), 0600); err != nil {
		t.Fatal(err)
	}
	if c.load("two", 100) != nil || c.load("one", 2) != nil {
		t.Fatal("read mismatched or oversized entry")
	}
	other.save(t.Context(), "one", value)
	extra := filepath.Join(dir, "keep.me")
	if err := os.WriteFile(extra, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(dir, c.name("partial")+"."+rand.Text()+".tmp")
	if err := os.WriteFile(orphan, value, 0600); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := purgeCache(c.source + "-"); err != nil || c.load("one", 100) != nil || !bytes.Equal(other.load("one", 100), value) {
		t.Fatal("source cache not isolated")
	}
	c.save(t.Context(), "one", value)
	if _, err := os.Lstat(orphan); !os.IsNotExist(err) {
		t.Fatal("incomplete cache entry left behind")
	}
	if c.load("one", 100) != nil {
		t.Fatal("canceled session restored cleared files")
	}
	root, err := openCache(false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for i := range 3 {
		other.save(t.Context(), strings.Repeat("X", i+1), value)
	}
	if err := trimCache(root, 2, 1<<20, ""); err != nil {
		t.Fatal(err)
	}
	if list, err := os.ReadDir(dir); err != nil || len(list) != 3 {
		t.Fatal("file count limit missed")
	}
	if err := trimCache(root, 2, 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := purgeCache(""); err != nil {
		t.Fatal(err)
	}
	other.save(t.Context(), "late", value)
	if list, err := os.ReadDir(dir); err != nil || len(list) != 1 || list[0].Name() != "keep.me" {
		t.Fatal("unsafe cleanup or in-flight write after clear")
	}
}
