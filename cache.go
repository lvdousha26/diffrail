package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/lvdousha26/diffrail/internal/full"
)

// The namespace owns only Diffrail files, outside the checkout. A cache key
// never doubles as a path, a credential, or a trusted file/line reference.
const (
	cacheDir        = "diffrail-topics"
	maxCacheBytes   = 128 << 20
	maxCacheEntries = 2048
)

var (
	cacheName       = regexp.MustCompile(`^[0-9a-f]{64}-[0-9a-f]{64}\.drt(\.[A-Z2-7]{26,64}\.tmp)?$`)
	cacheMu         sync.Mutex
	cacheGeneration atomic.Uint64
	errCache        = errors.New("topic cache unavailable")
)

type topicCache struct {
	owner             context.Context
	source, namespace string
	generation        uint64
	warning           atomic.Bool
}

func fingerprint(parts ...string) string {
	b, _ := json.Marshal(parts)
	key := sha256.Sum256(b)
	return hex.EncodeToString(key[:])
}

func (c *topicCache) name(key string) string {
	return c.source + "-" + fingerprint("v1", c.namespace, key) + ".drt"
}

func openCache(create bool) (*os.Root, error) {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return nil, errCache
	}
	dir := filepath.Join(base, cacheDir)
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errCache
	}
	return os.OpenRoot(dir)
}

// Bind the checksum to the requested input so that a truncated or misplaced
// file cannot silently return a different review. Validate the payload too.
func cacheDigest(name string, data []byte) []byte {
	h := sha256.New()
	io.WriteString(h, name)
	h.Write(data)
	return h.Sum(nil)
}

func (c *topicCache) load(key string, limit int) []byte {
	if c == nil || c.generation != cacheGeneration.Load() {
		return nil
	}
	root, err := openCache(false)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			c.warning.Store(true)
		}
		return nil
	}
	defer root.Close()
	name := c.name(key)
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit+sha256.Size) {
		c.warning.Store(true)
		return nil
	}
	f, err := root.Open(name)
	if err != nil {
		c.warning.Store(true)
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(limit+sha256.Size+1)))
	if err != nil || len(b) <= sha256.Size || len(b) > limit+sha256.Size ||
		!bytes.Equal(b[:sha256.Size], cacheDigest(name, b[sha256.Size:])) {
		c.warning.Store(true)
		return nil
	}
	return b[sha256.Size:]
}

func (c *topicCache) save(ctx context.Context, key string, data []byte) {
	if c == nil || len(data) == 0 {
		return
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	// Forget cancels the owner before purging. The request's cancellation
	// callback may still be waiting to run when a completed response arrives.
	if ctx.Err() != nil || c.owner.Err() != nil || c.generation != cacheGeneration.Load() {
		return
	}
	if len(data) > full.MaxSnapshotBytes || writeCache(c.name(key), data) != nil {
		c.warning.Store(true)
	}
}

func writeCache(name string, data []byte) error {
	root, err := openCache(true)
	if err != nil {
		return err
	}
	defer root.Close()
	// Recognizable even after an interrupted write, for explicit cleanup.
	temp := name + "." + rand.Text() + ".tmp"
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	if _, err = f.Write(cacheDigest(name, data)); err == nil {
		_, err = f.Write(data)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = root.Rename(temp, name); err != nil {
		return err
	}
	return trimCache(root, maxCacheEntries, maxCacheBytes, "")
}

// Remove only our own regular files. Clearing never follows a link or
// recursively deletes a directory, even if the cache directory is shared.
func trimCache(root *os.Root, count int, size int64, prefix string) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var files []fs.FileInfo
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) || !cacheName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			files = append(files, info)
			size -= info.Size()
		}
	}
	if size >= 0 && len(files) <= count {
		return nil
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for i, file := range files {
		if size >= 0 && len(files)-i <= count {
			break
		}
		if err := root.Remove(file.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		size += file.Size()
	}
	return nil
}

func purgeCache(prefix string) error {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if prefix == "" {
		cacheGeneration.Add(1)
	}
	root, err := openCache(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return trimCache(root, 0, 0, prefix)
}

func clearCache(w http.ResponseWriter, r *http.Request) {
	var q struct {
		All bool `json:"all"`
	}
	if !decodeRequest(w, r, 128, &q) {
		return
	}
	if !q.All {
		fail(w, http.StatusBadRequest, "confirm cache removal")
		return
	}
	if purgeCache("") != nil {
		fail(w, http.StatusInternalServerError, errCache.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
