// Package review reads the current changes in a local Git working tree.
package review

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxPatch = 4 << 20
	maxList  = 32 << 20
)

var ErrTooLarge = errors.New("Git output exceeds the size limit")
var ErrStale = errors.New("file changed since the last scan")

type Repo struct {
	Dir string
}

type Snapshot struct {
	Branch string `json:"branch"`
	Head   string `json:"head"`
	Files  []File `json:"files"`
}

type File struct {
	Path     string `json:"path"`
	OldPath  string `json:"oldPath"`
	Status   string `json:"status"`
	Revision string `json:"revision"`
	Added    int    `json:"added"`
	Deleted  int    `json:"deleted"`
	Binary   bool   `json:"binary"`

	// Preserve the comparison base chosen by Scan, including an unborn
	// branch's empty tree or a deleted path's original blob.
	base     string
	header   string
	worktree os.FileInfo
}

// Current checks for edits made between listing a file and reading it. Git's
// raw record covers object IDs, but uses zero for a dirty working copy.
func (r *Repo) Current(file File) bool {
	root, err := os.OpenRoot(r.Dir)
	if err != nil {
		return false
	}
	defer root.Close()
	got, err := root.Lstat(file.Path)
	want := file.worktree
	if err != nil {
		// A directory replaced by a file also hides every deleted child.
		return want == nil && file.Status == "D"
	}
	return want != nil && got.ModTime().Equal(want.ModTime()) &&
		got.Size() == want.Size() && got.Mode() == want.Mode()
}

func Open(ctx context.Context, dir string) (*Repo, error) {
	r := &Repo{Dir: dir}
	top, err := r.git(ctx, maxList, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	r.Dir = filepath.Clean(strings.TrimSuffix(top, "\n"))
	if !filepath.IsAbs(r.Dir) {
		return nil, errors.New("Git did not return a working tree root")
	}
	return r, nil
}

// Bound both streams while Git runs. Dropping excess diagnostic text must
// never turn a warning into a failed diff.
type output struct {
	text  strings.Builder
	limit int
	full  bool
	stop  context.CancelFunc
}

func (b *output) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.text.Len())
	b.text.Write(p[:n])
	if n < len(p) {
		b.full = true
		if b.stop != nil {
			b.stop()
		}
	}
	return len(p), nil
}

// Git hooks may pass GIT_DIR, GIT_INDEX_FILE, pathspec and diff settings
// that would redirect the viewer or its test fixtures to another repository.
func gitEnv() []string {
	var clean []string
	for _, env := range os.Environ() {
		if len(env) < 4 || !strings.EqualFold(env[:4], "GIT_") {
			clean = append(clean, env)
		}
	}
	return append(clean, "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
}

func (r *Repo) git(ctx context.Context, limit int, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	flags := []string{
		"--no-pager", "--no-optional-locks", "--literal-pathspecs",
		"-c", "diff.autoRefreshIndex=false", "-c", "core.fsmonitor=false",
		"-c", "core.quotePath=false", "-c", "color.ui=false",
	}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = r.Dir
	cmd.WaitDelay = time.Second
	cmd.Env = gitEnv()
	out, diagnostic := &output{limit: limit, stop: cancel}, &output{limit: 16 << 10}
	cmd.Stdout, cmd.Stderr = out, diagnostic
	err := cmd.Run()
	if out.full {
		return "", ErrTooLarge
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(diagnostic.text.String()))
	}
	return out.text.String(), nil
}

func validMode(mode string) bool {
	return mode == "all" || mode == "staged" || mode == "unstaged"
}

func validPath(path string) bool {
	if _, err := filepath.Localize(path); err != nil || path == "." || strings.ContainsRune(path, 0) {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		name := strings.TrimRight(part, " .")
		if strings.EqualFold(name, ".git") || strings.EqualFold(name, "git~1") {
			return false
		}
	}
	return true
}

func diffArgs(mode, base string) []string {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--find-renames",
		"--submodule=short", "--ignore-submodules=none"}
	switch mode {
	case "all":
		return append(args, base)
	case "staged":
		return append(args, "--cached")
	default:
		return args
	}
}

// Patch uses exactly the paths of one Scan result. Both sides of a rename
// are needed for Git to emit a single rename instead of just an addition.
func (r *Repo) Patch(ctx context.Context, mode string, file File, contextLines int) (string, error) {
	if !validMode(mode) {
		return "", errors.New("invalid diff mode")
	}
	if !validPath(file.Path) || file.OldPath != "" && !validPath(file.OldPath) {
		return "", errors.New("invalid diff path")
	}
	if contextLines < 0 || contextLines > 1_000_000 {
		return "", errors.New("invalid context line count")
	}
	contextArg := fmt.Sprintf("--unified=%d", contextLines)
	if file.Status == "?" {
		if mode == "staged" {
			return "", errors.New("untracked files have no staged diff")
		}
		return r.newFilePatch(ctx, file.Path)
	}
	if mode == "unstaged" && file.Status == "U" {
		// A combined diff has three columns. Show the conflict against ours.
		mode = "all"
	}
	args := diffArgs(mode, cmp.Or(file.base, "HEAD"))
	// Even a literal pathspec can match a directory on the other side.
	// Filter before generating the patch so large descendants don't consume
	// the selected file's preview budget.
	switch file.Status {
	case "A", "D":
		args = append(args, "--no-renames", "--diff-filter="+file.Status)
	case "R":
		args = append(args, "--diff-filter=R")
	}
	args = append(args, "--raw", "--no-abbrev", "-z", "--patch", contextArg, "--src-prefix=a/", "--dst-prefix=b/",
		"--output-indicator-new=+", "--output-indicator-old=-", "--output-indicator-context= ", "--", file.Path)
	if file.OldPath != "" {
		args = append(args, file.OldPath)
	}
	output, err := r.git(ctx, maxPatch, args...)
	if err != nil {
		return "", err
	}
	return singlePatch(output, file)
}

// Match Git's unquoted NUL-delimited names, not the human-readable patch
// headers. A patch body line always has a prefix, so it cannot start a new
// "diff --git" section.
func singlePatch(output string, file File) (string, error) {
	raw, patch, ok := strings.Cut(output, "\x00\x00")
	if !ok {
		return "", ErrStale
	}
	const boundary = "\ndiff --git "
	if file.OldPath == "" {
		header, path, ok := strings.Cut(raw, "\x00")
		// A type change can have deletion and creation sections for the
		// same name, represented by a single raw record.
		if !ok || path != file.Path || file.Status != "T" && strings.Contains(patch, boundary) ||
			(file.Status != "U" && header != file.header) {
			return "", ErrStale
		}
		return patch, nil
	}
	// Crossing renames can match both directory prefixes. Each rename
	// contributes a raw header, source and destination, then one patch.
	fields := strings.Split(raw, "\x00")
	if len(fields) != 3*(1+strings.Count(patch, boundary)) {
		return "", ErrStale
	}
	for len(fields) > 0 {
		end := len(patch)
		if n := strings.Index(patch, boundary); n >= 0 {
			end = n + 1
		}
		if fields[0] == file.header && fields[1] == file.OldPath && fields[2] == file.Path {
			return patch[:end], nil
		}
		fields, patch = fields[3:], patch[end:]
	}
	return "", ErrStale
}
