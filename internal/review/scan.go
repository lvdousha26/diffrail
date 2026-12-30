package review

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

type status struct {
	branch, head string
	probe        string
	tracked      bool
	info         map[string]os.FileInfo
	untracked    []string
	conflicts    map[string]string
}

func (r *Repo) status(ctx context.Context) (status, error) {
	// Rename detection runs once in the actual diff, not on each poll.
	raw, err := r.git(ctx, maxList, "status", "--porcelain=v2", "--branch",
		"--no-ahead-behind", "--no-renames", "--ignore-submodules=none", "-uall", "-z")
	if err != nil {
		return status{}, err
	}
	root, err := os.OpenRoot(r.Dir)
	if err != nil {
		return status{}, err
	}
	defer root.Close()
	s := status{info: make(map[string]os.FileInfo), conflicts: make(map[string]string)}
	h := sha256.New()
	io.WriteString(h, raw)
	for record := range strings.SplitSeq(raw, "\x00") {
		if err := ctx.Err(); err != nil {
			return status{}, err
		}
		kind, rest, _ := strings.Cut(record, " ")
		var path string
		switch kind {
		case "#":
			key, value, _ := strings.Cut(rest, " ")
			if key == "branch.head" {
				s.branch = value
			} else if key == "branch.oid" && value != "(initial)" {
				s.head = value
			}
			continue
		case "?":
			if strings.HasSuffix(rest, "/") {
				continue // nested, untracked Git repository
			}
			path = rest
			s.untracked = append(s.untracked, path)
		case "1", "u":
			s.tracked = true
			// Ordinary records have 8 fields before the path, conflicts 10.
			count := 9
			if kind == "u" {
				count = 11
			}
			fields := strings.SplitN(record, " ", count)
			if len(fields) != count {
				return status{}, errors.New("invalid Git status record")
			}
			path = fields[count-1]
			if kind == "u" {
				s.conflicts[path] = record
			}
		default:
			continue
		}
		if !validPath(path) {
			return status{}, fmt.Errorf("unsupported Git path %q", path)
		}
		// Porcelain alone misses repeated edits to an already dirty file.
		if info, err := root.Lstat(path); err == nil {
			s.info[path] = info
			fmt.Fprintf(h, "%d %d %d\x00", info.ModTime().UnixNano(), info.Size(), info.Mode())
		} else {
			io.WriteString(h, "missing\x00")
		}
	}
	s.probe = hex.EncodeToString(h.Sum(nil))
	return s, nil
}

// Probe only runs status and stats the changed paths.
func (r *Repo) Probe(ctx context.Context) (string, error) {
	if r.static != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return r.static.probe, nil
	}
	s, err := r.status(ctx)
	return s.probe, err
}

type change struct {
	File
	modes, before, after string
}

// Git emits separate NUL-delimited raw and numstat sections. Join by path:
// a timestamp-only change can have a raw entry but no numstat entry.
func parseChanges(text, base string) (map[string]*change, error) {
	raw := make(map[string]*change)
	found := make(map[string]*change)
	next := func() string {
		var field string
		field, text, _ = strings.Cut(text, "\x00")
		return field
	}
	for text != "" {
		record := next()
		if strings.HasPrefix(record, ":") {
			parts := strings.Fields(record)
			if len(parts) != 5 {
				return nil, errors.New("invalid Git raw diff")
			}
			f := File{Status: parts[4][:1], Path: next(), base: base, header: strings.Clone(record)}
			if f.Status == "R" || f.Status == "C" {
				f.OldPath, f.Path = f.Path, next()
			}
			if !validPath(f.Path) || f.OldPath != "" && !validPath(f.OldPath) {
				return nil, errors.New("invalid Git diff path")
			}
			raw[f.Path] = &change{File: f, modes: parts[0] + parts[1], before: parts[2], after: parts[3]}
			continue
		}
		added, rest, _ := strings.Cut(record, "\t")
		deleted, path, _ := strings.Cut(rest, "\t")
		if path == "" {
			next() // old path; use the destination for renames and copies
			path = next()
		}
		c := raw[path]
		if c == nil {
			return nil, errors.New("Git numstat does not match raw diff")
		}
		if added == "-" && deleted == "-" {
			c.Binary = true
		} else {
			a, errA := strconv.Atoi(added)
			d, errD := strconv.Atoi(deleted)
			if errA != nil || errD != nil || a < 0 || d < 0 {
				return nil, errors.New("invalid Git numstat")
			}
			c.Added += a
			c.Deleted += d
			c.hasStats = true
		}
		found[path] = c
	}
	return found, nil
}

func (r *Repo) changes(ctx context.Context, mode, base string, paths ...string) (map[string]*change, error) {
	args := append(diffArgs(mode, base), "--raw", "--numstat", "--no-abbrev", "-z", "--")
	raw, err := r.git(ctx, maxList, append(args, paths...)...)
	if err != nil {
		return nil, err
	}
	return parseChanges(raw, base)
}

func (r *Repo) comparePath(ctx context.Context, files map[string]*change, path, base string) error {
	net, err := r.changes(ctx, "all", base, path)
	if err != nil {
		return err
	}
	if net[path] == nil {
		delete(files, path)
	} else {
		files[path] = net[path]
	}
	return nil
}

// The Git diff does not see untracked files. If a staged removal or
// rename was followed by recreating the old name, restore its original
// blob as the baseline for that one path in the combined view.
func (r *Repo) addUntracked(ctx context.Context, mode string, files map[string]*change, paths []string) error {
	originals := make(map[string]*change)
	if mode == "all" {
		for _, c := range files {
			switch c.Status {
			case "D":
				originals[c.Path] = c
			case "R":
				originals[c.OldPath] = c
			}
		}
	}
	for _, path := range paths {
		old := originals[path]
		if old == nil {
			files[path] = &change{File: File{Path: path, Status: "?"}}
			continue
		}
		if old.Status == "R" {
			// The destination is now a separate addition.
			if err := r.comparePath(ctx, files, old.Path, old.base); err != nil {
				return err
			}
		}
		if err := r.comparePath(ctx, files, path, old.before); err != nil {
			return err
		}
	}
	return nil
}

// Scan compares the working tree with HEAD (all), the index with HEAD
// (staged), or the working tree with the index (unstaged).
func (r *Repo) Scan(ctx context.Context, mode string) (Snapshot, error) {
	s, _, err := r.Refresh(ctx, mode, "")
	return s, err
}

// Refresh reuses one status pass for polling and scanning. Supply the last
// successful probe for this mode, or an empty string to force a full scan.
// If unchanged, the returned snapshot is the zero value.
func (r *Repo) Refresh(ctx context.Context, mode, previousProbe string) (Snapshot, string, error) {
	if !r.validMode(mode) {
		return Snapshot{}, "", errors.New("invalid diff mode")
	}
	if r.static != nil {
		probe, err := r.Probe(ctx)
		if err != nil || probe == previousProbe {
			return Snapshot{}, probe, err
		}
		s := r.static.Snapshot
		s.Files = slices.Clone(s.Files)
		return s, probe, nil
	}
	s, err := r.status(ctx)
	if err != nil {
		return Snapshot{}, "", err
	}
	if s.probe == previousProbe {
		return Snapshot{}, s.probe, nil
	}
	snapshot, err := r.scan(ctx, mode, s)
	if err != nil {
		return Snapshot{}, "", err
	}
	return snapshot, s.probe, nil
}

// Hash an empty stream without -w. Works for SHA-1 and SHA-256 repos.
func (r *Repo) emptyTree(ctx context.Context) (string, error) {
	empty, err := r.git(ctx, 128, "hash-object", "-t", "tree", "--stdin")
	return strings.TrimSpace(empty), err
}

func (r *Repo) scan(ctx context.Context, mode string, s status) (Snapshot, error) {
	base := s.head
	if s.tracked && mode == "all" && base == "" {
		var err error
		base, err = r.emptyTree(ctx)
		if err != nil {
			return Snapshot{}, err
		}
	}
	changes := make(map[string]*change)
	if s.tracked {
		var err error
		changes, err = r.changes(ctx, mode, base)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if mode != "staged" && len(s.untracked) > 0 {
		if err := r.addUntracked(ctx, mode, changes, s.untracked); err != nil {
			return Snapshot{}, err
		}
	}
	for path, record := range s.conflicts {
		if changes[path] == nil {
			changes[path] = &change{File: File{Path: path, base: base}}
		}
		changes[path].Status = "U"
		changes[path].before = record
	}
	root, err := os.OpenRoot(r.Dir)
	if err != nil {
		return Snapshot{}, err
	}
	defer root.Close()
	result := Snapshot{Branch: s.branch, Head: s.head, Files: make([]File, 0, len(changes))}
	for _, c := range changes {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		c.revision(root, mode, s.info[c.Path])
		result.Files = append(result.Files, c.File)
	}
	slices.SortFunc(result.Files, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	return result, nil
}

// Use per-file object IDs rather than HEAD, so an unrelated commit doesn't
// clear a review. Hash the actual text for working files within the limit.
func (c *change) revision(root *os.Root, mode string, info os.FileInfo) {
	c.worktree = info
	c.scanMode = mode
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00", mode, c.Path, c.OldPath, c.Status, c.modes, c.before)
	if mode == "staged" || c.Status == "D" {
		io.WriteString(h, c.after)
	} else if info != nil {
		if c.Status == "?" {
			fmt.Fprintf(h, "%o\x00", info.Mode()&0111)
		}
		data, err := readWorkFile(root, c.Path, info)
		if err != nil {
			fmt.Fprintf(h, "%s %d %d %d", c.after, info.ModTime().UnixNano(), info.Size(), info.Mode())
		} else {
			h.Write(data)
			if c.Status == "?" {
				c.Added, c.Binary = newFileStats(data)
				c.hasStats = !c.Binary
			}
		}
	}
	c.Revision = hex.EncodeToString(h.Sum(nil)[:16])
}
