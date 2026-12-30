package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lvdousha26/diffrail/internal/intake"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Only CLI arguments may designate local paths. Browser imports carry the
// selected bytes, never instructions to read a path from elsewhere on disk.
func openSelection(ctx context.Context, args []string, project bool) (*review.Repo, error) {
	if len(args) > 2 || project && len(args) > 1 {
		return nil, intake.ErrInput
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	implicit := len(args) == 0
	if implicit {
		args = []string{"."}
	}
	if len(args) == 1 {
		name := args[0]
		if !project && strings.Contains(name, "://") {
			return intake.Pull(ctx, name)
		}
		info, err := os.Stat(name)
		if err != nil {
			return nil, err
		}
		if project && !info.IsDir() {
			return nil, errors.New("--project requires a directory")
		}
		if info.IsDir() && !project {
			repo, err := openRepo(ctx, name)
			if err == nil {
				return repo, nil
			}
			// Never silently scan an entire worktree if Git refuses to open
			// it. A double-click outside a worktree starts an empty chooser.
			if hasGitMarker(name) || ctx.Err() != nil {
				return nil, err
			}
			if implicit {
				return review.NewStatic("Diffrail", "welcome", nil, 0)
			}
		}
	}
	var inputs []intake.Input
	for _, name := range args {
		in, err := intake.Load(ctx, name)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, in)
	}
	return intake.Open(ctx, inputs...)
}

func openRepo(ctx context.Context, dir string) (*review.Repo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return review.Open(ctx, dir)
}

func hasGitMarker(dir string) bool {
	d, err := filepath.Abs(dir)
	if err != nil {
		return true
	}
	for {
		if _, err := os.Lstat(filepath.Join(d, ".git")); !errors.Is(err, os.ErrNotExist) {
			return true
		}
		// A bare Git repository stores these directly at its root. Its
		// internals are not a project snapshot and there is no worktree.
		if head, err := os.Lstat(filepath.Join(d, "HEAD")); err == nil && head.Mode().IsRegular() {
			objects, e1 := os.Lstat(filepath.Join(d, "objects"))
			refs, e2 := os.Lstat(filepath.Join(d, "refs"))
			if e1 == nil && e2 == nil && objects.IsDir() && refs.IsDir() {
				return true
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		d = parent
	}
}
