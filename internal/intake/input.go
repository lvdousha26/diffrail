// Package intake turns explicit local selections and public PRs into
// immutable reviews. Browser-supplied names never become local file paths.
package intake

import (
	"errors"
	"path"
	"strings"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/review"
	"github.com/lvdousha26/diffrail/internal/unified"
)

type Input struct {
	Name    string
	Folder  bool
	Files   []Entry
	Skipped int
	// A symlink can hide a whole subtree. Keep its relative name so
	// comparing this input cannot invent changes on the other side.
	omitted map[string]bool
}

type Entry struct {
	Path string
	Data []byte
}

var (
	ErrInput   = errors.New("select one file, one folder, or two of the same kind")
	ErrPath    = errors.New("invalid or duplicate source path")
	ErrPrivate = errors.New("credential directories cannot be imported")
)

func safePath(name string) bool {
	return len(name)+2 <= review.MaxPathBytes && strings.Count(name, "/") <= 64 && review.ValidStaticPath(name)
}

// SkipPath applies to directory imports, not to explicit document selections.
// A directory is a content snapshot, independent of Git's global ignore rules.
func SkipPath(name string) bool {
	if outline.SensitivePath(name) {
		return true
	}
	for part := range strings.SplitSeq(strings.ToLower(name), "/") {
		switch strings.TrimRight(part, " .") {
		case ".git", "git~1", ".hg", ".svn", "node_modules", "vendor", ".venv", "venv", ".cache", ".next", "__pycache__", "target", "dist", "build", ".idea", ".vs", ".gradle", ".terraform":
			return true
		}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".exe", ".dll", ".so", ".dylib", ".obj", ".o", ".a", ".class", ".jar", ".pyc", ".wasm",
		".zip", ".tar", ".gz", ".bz2", ".xz", ".7z", ".rar", ".iso", ".bin", ".lib", ".pdb",
		".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".avif", ".tiff", ".ttf", ".woff", ".woff2",
		".mp3", ".mp4", ".wav", ".mov", ".webm", ".avi", ".mkv", ".flac", ".sqlite", ".db":
		return true
	}
	return false
}

func (in Input) check() error {
	if in.Folder && outline.SensitivePath(in.Name) {
		return ErrPrivate
	}
	if !safePath(in.Name) || strings.Contains(in.Name, "/") || in.Skipped < 0 || in.Skipped > 1_000_000 {
		return ErrPath
	}
	if !in.Folder && (len(in.Files) != 1 || in.Files[0].Path != in.Name || in.Skipped != 0) {
		return ErrInput
	}
	if len(in.Files) > unified.MaxFiles {
		return unified.ErrTooLarge
	}
	seen := make(map[string]bool, len(in.Files))
	n := 0
	for _, e := range in.Files {
		if !safePath(e.Path) || seen[e.Path] {
			return ErrPath
		}
		seen[e.Path] = true
		n += len(e.Data)
		if n > unified.MaxBytes {
			return unified.ErrTooLarge
		}
	}
	return nil
}

func (in Input) hides(name string) bool {
	if len(in.omitted) == 0 {
		return false
	}
	for name != "." {
		if in.omitted[name] {
			return true
		}
		name = path.Dir(name)
	}
	return false
}
