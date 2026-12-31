// Package review reads a Git working tree or an immutable, in-memory source.
package review

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/lvdousha26/diffrail/internal/command"
)

const (
	maxPatch   = 4 << 20
	maxList    = 32 << 20
	gitTimeout = 30 * time.Second
)

var ErrTooLarge = errors.New("Git output exceeds the size limit")
var ErrStale = errors.New("file changed since the last scan")

type Repo struct {
	Dir    string
	Kind   string
	static *staticSnapshot
}

type Snapshot struct {
	Branch  string `json:"branch"`
	Head    string `json:"head"`
	Files   []File `json:"files"`
	Kind    string `json:"kind,omitempty"`
	Paper   bool   `json:"paper,omitempty"` // Suggested reading mode for a single document.
	Skipped int    `json:"skipped,omitempty"`
}

type File struct {
	Path     string `json:"path"`
	OldPath  string `json:"oldPath"`
	Status   string `json:"status"`
	Revision string `json:"revision"`
	Added    int    `json:"added"`
	Deleted  int    `json:"deleted"`
	Binary   bool   `json:"binary"`
	Reading  bool   `json:"reading,omitempty"`
	Lines    int    `json:"lines,omitempty"`

	// Preserve the comparison base chosen by Scan, including an unborn
	// branch's empty tree or a deleted path's original blob.
	base        string
	header      string
	worktree    os.FileInfo
	scanMode    string
	hasStats    bool
	staticIndex int // One-based position in the immutable snapshot. Zero for Git.
}

// HasStats reports whether Scan obtained line counts. An empty untracked
// file has known zero counts, while a large untracked file is not read.
func (f File) HasStats() bool { return f.hasStats }

var rawModes = regexp.MustCompile(`^:([0-7]{6}) ([0-7]{6})(?: |$)`)

// Modes returns the source and destination Git modes, or empty strings
// when unavailable. A missing side of a creation or deletion is 000000.
func (f File) Modes() (oldMode, newMode string) {
	if f.Status == "?" {
		if f.worktree == nil || !f.worktree.Mode().IsRegular() {
			return "", ""
		}
		return "000000", workFileMode(f.worktree.Mode())
	}
	if fields := rawModes.FindStringSubmatch(f.header); fields != nil {
		return fields[1], fields[2]
	}
	return "", ""
}

// CanSummarize excludes known binary files, symlinks and gitlinks. For
// large files, WalkChanges still checks the encoding as it reads.
func (f File) CanSummarize() bool {
	if f.Binary || f.scanMode == "staged" && f.Status == "U" {
		return false
	}
	if f.staticIndex == 0 && f.scanMode != "staged" && f.Status != "D" &&
		(f.worktree == nil || !f.worktree.Mode().IsRegular()) {
		return false
	}
	oldMode, newMode := f.Modes()
	return oldMode != "120000" && newMode != "120000" && oldMode != "160000" && newMode != "160000"
}

// Current checks for edits made between listing a file and reading it. Git's
// raw record covers object IDs, but uses zero for a dirty working copy.
func (r *Repo) Current(file File) bool {
	if r.static != nil || file.staticIndex != 0 {
		i := file.staticIndex - 1
		return r.static != nil && i >= 0 && i < len(r.static.Files) && r.static.Files[i] == file
	}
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

func (r *Repo) gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	flags := []string{
		"--no-pager", "--no-optional-locks", "--literal-pathspecs",
		"-c", "diff.autoRefreshIndex=false", "-c", "core.fsmonitor=false",
		"-c", "core.quotePath=false", "-c", "color.ui=false",
	}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	command.Hide(cmd)
	cmd.Dir = r.Dir
	cmd.WaitDelay = time.Second
	cmd.Env = gitEnv()
	return cmd
}

func (r *Repo) git(ctx context.Context, limit int, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := r.gitCommand(ctx, args...)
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

func (r *Repo) validMode(mode string) bool {
	return mode == "all" || r.static == nil && (mode == "staged" || mode == "unstaged")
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

func (r *Repo) validatePatch(mode string, file File) error {
	if !r.validMode(mode) {
		return errors.New("invalid diff mode")
	}
	if r.static != nil || file.staticIndex != 0 {
		if !r.Current(file) {
			return ErrStale
		}
		return nil
	}
	if !validPath(file.Path) || file.OldPath != "" && !validPath(file.OldPath) {
		return errors.New("invalid diff path")
	}
	if file.Status == "?" && mode == "staged" {
		return errors.New("untracked files have no staged diff")
	}
	return nil
}

// Patch uses exactly the paths of one Scan result. Both sides of a rename
// are needed for Git to emit a single rename instead of just an addition.
func (r *Repo) Patch(ctx context.Context, mode string, file File, contextLines int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := r.validatePatch(mode, file); err != nil {
		return "", err
	}
	if contextLines < 0 || contextLines > 1_000_000 {
		return "", errors.New("invalid context line count")
	}
	if r.static != nil {
		patch := r.static.data[file.staticIndex-1].patch
		if len(patch) > maxPatch {
			return "", ErrTooLarge
		}
		return patch, nil
	}
	if file.Status == "?" {
		return r.newFilePatch(ctx, file.Path)
	}
	output, err := r.git(ctx, maxPatch, patchArgs(mode, file, contextLines)...)
	if err != nil {
		return "", err
	}
	return singlePatch(output, file)
}

func patchArgs(mode string, file File, contextLines int) []string {
	contextArg := fmt.Sprintf("--unified=%d", contextLines)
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
	return args
}

// Match Git's unquoted NUL-delimited names. The section number is one-based.
func patchSection(raw string, file File) (selected, total int, err error) {
	if file.OldPath == "" {
		header, path, ok := strings.Cut(raw, "\x00")
		if !ok || path != file.Path || (file.Status != "U" && header != file.header) {
			return 0, 0, ErrStale
		}
		return 1, 1, nil
	}
	// Crossing renames can match both directory prefixes. Each rename
	// contributes a raw header, source and destination, then one patch.
	fields := strings.Split(raw, "\x00")
	if len(fields)%3 != 0 {
		return 0, 0, ErrStale
	}
	for i := 0; i < len(fields); i += 3 {
		if fields[i] == file.header && fields[i+1] == file.OldPath && fields[i+2] == file.Path {
			return i/3 + 1, len(fields) / 3, nil
		}
	}
	return 0, 0, ErrStale
}

// A patch body line always has a prefix, so it cannot start a new section.
func singlePatch(output string, file File) (string, error) {
	raw, patch, ok := strings.Cut(output, "\x00\x00")
	if !ok {
		return "", ErrStale
	}
	selected, total, err := patchSection(raw, file)
	if err != nil {
		return "", err
	}
	// Type changes may have two sections for a single raw record.
	if file.Status == "T" {
		return patch, nil
	}
	const boundary = "\ndiff --git "
	if total != 1+strings.Count(patch, boundary) {
		return "", ErrStale
	}
	for i := 1; i < selected; i++ {
		patch = patch[strings.Index(patch, boundary)+1:]
	}
	if end := strings.Index(patch, boundary); end >= 0 {
		patch = patch[:end+1]
	}
	return patch, nil
}
