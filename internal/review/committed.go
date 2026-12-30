package review

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
)

var fullObjectID = regexp.MustCompile(`(?i)^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)

// Committed returns the previously listed paths with a net change between
// two commits on the same branch, once each in input order. An empty before
// denotes an unborn branch. Callers must check branch identity separately:
// object IDs alone cannot distinguish a commit from a checkout to a descendant.
func (r *Repo) Committed(ctx context.Context, before, after string, paths []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.static != nil {
		return nil, nil
	}
	if !fullObjectID.MatchString(after) || before != "" && (len(before) != len(after) || !fullObjectID.MatchString(before)) {
		return nil, errors.New("invalid commit ID")
	}
	before, after = strings.ToLower(before), strings.ToLower(after)
	wanted := make(map[string]bool)
	remaining := maxList
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(path) >= remaining {
			return nil, ErrTooLarge
		}
		remaining -= len(path) + 1
		if !validPath(path) {
			return nil, errors.New("invalid diff path")
		}
		wanted[path] = false
	}
	if before == after || len(wanted) == 0 {
		return nil, nil
	}

	// Check the resolved IDs too: a 40-character string may be accepted
	// as an abbreviated commit name in a SHA-256 repository.
	args := []string{"rev-parse", "--revs-only", "--end-of-options", after + "^{commit}"}
	expected := after + "\n"
	if before != "" {
		args = append(args, before+"^{commit}")
		expected += before + "\n"
	}
	resolved, err := r.git(ctx, 256, args...)
	if err != nil {
		return nil, err
	}
	if resolved != expected {
		return nil, errors.New("expected complete commit IDs")
	}

	if before == "" {
		before, err = r.emptyTree(ctx)
	} else {
		_, err = r.git(ctx, 128, "merge-base", "--is-ancestor", before, after)
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil // rewind or rewritten history
		}
	}
	if err != nil {
		return nil, err
	}

	// Never pass the previous path list to Git. With rename detection off
	// both endpoints appear as individual NUL-delimited names.
	args = append(diffArgs("all", before), "--no-renames", "--name-only", "-z", after, "--")
	names, err := r.git(ctx, maxList, args...)
	if err != nil {
		return nil, err
	}
	for path := range strings.SplitSeq(names, "\x00") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := wanted[path]; ok {
			wanted[path] = true
		}
	}
	var result []string
	for _, path := range paths {
		if wanted[path] {
			result = append(result, path)
			delete(wanted, path)
		}
	}
	return result, nil
}
