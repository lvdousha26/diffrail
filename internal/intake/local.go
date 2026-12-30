package intake

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/unified"
)

const (
	maxLocalDepth   = 64
	maxLocalEntries = 4 * unified.MaxFiles
)

var errLocalChanged = errors.New("source changed during import")

// Load snapshots an explicitly selected CLI path. A failed read invalidates
// the entire selection so a missing entry never becomes a spurious deletion.
func Load(ctx context.Context, path string) (Input, error) {
	if err := ctx.Err(); err != nil {
		return Input{}, err
	}
	if path == "" {
		return Input{}, ErrPath
	}
	full, err := filepath.Abs(path)
	if err != nil {
		return Input{}, err
	}
	name := filepath.Base(full)
	if !safePath(name) {
		return Input{}, ErrPath
	}
	if outline.SensitivePath(filepath.Dir(full)) {
		return Input{}, ErrPrivate
	}
	parent, err := selectionParent(ctx, filepath.Dir(full))
	if err != nil {
		return Input{}, err
	}
	defer parent.Close()
	s := localScan{input: Input{Name: name}}
	if err := s.entry(ctx, parent, name, name, 0); err != nil {
		return Input{}, err
	}
	slices.SortFunc(s.input.Files, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	if err := s.input.check(); err != nil {
		return Input{}, err
	}
	if err := ctx.Err(); err != nil {
		return Input{}, err
	}
	return s.input, nil
}

// OpenRoot follows links in its initial path. Check each ancestor without
// requiring listing permission on directories above the selection.
func selectionParent(ctx context.Context, dir string) (*os.Root, error) {
	volume := filepath.VolumeName(dir)
	if strings.HasPrefix(volume, `\\.\`) || strings.HasPrefix(volume, `\\?\`) {
		return nil, ErrPath
	}
	sep := string(filepath.Separator)
	parent := volume + sep
	for part := range strings.SplitSeq(strings.TrimPrefix(filepath.Dir(dir), volume), sep) {
		if part == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		parent = filepath.Join(parent, part)
		info, err := os.Lstat(parent)
		if err != nil {
			return nil, err
		}
		if info.Mode().Type() != os.ModeDir {
			return nil, ErrPath
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	return localDir(nil, dir, info)
}

func localDir(parent *os.Root, name string, info os.FileInfo) (*os.Root, error) {
	// IsDir alone also accepts some Windows reparse points.
	if info.Mode().Type() != os.ModeDir {
		return nil, ErrPath
	}
	open := os.OpenRoot
	if parent != nil {
		open = parent.OpenRoot
	}
	dir, err := open(name)
	if err != nil {
		return nil, err
	}
	actual, err := dir.Stat(".")
	if err == nil && !os.SameFile(info, actual) {
		err = errLocalChanged
	}
	if err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

type localScan struct {
	input         Input
	visited, size int
}

func (s *localScan) entry(ctx context.Context, parent *os.Root, name, rel string, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth != 0 {
		s.visited++
		if s.visited > maxLocalEntries {
			return unified.ErrTooLarge
		}
		if SkipPath(rel) {
			s.input.Skipped++
			return nil
		}
		if !safePath(rel) {
			return ErrPath
		}
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	switch info.Mode().Type() {
	case os.ModeDir:
		if depth > maxLocalDepth {
			return unified.ErrTooLarge
		}
		if depth == 0 {
			if outline.SensitivePath(name) {
				return ErrPrivate
			}
			s.input.Folder, rel = true, ""
		}
		err = s.folder(ctx, parent, name, rel, depth, info)
	case 0:
		err = s.file(parent, name, rel, info)
	default:
		if depth == 0 {
			return ErrPath
		}
		if s.input.omitted == nil {
			s.input.omitted = make(map[string]bool)
		}
		s.input.omitted[rel] = true
		s.input.Skipped++
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	after, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(info, after) || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return errLocalChanged
	}
	return nil
}

func (s *localScan) folder(ctx context.Context, parent *os.Root, name, prefix string, depth int, info os.FileInfo) error {
	dir, err := localDir(parent, name, info)
	if err != nil {
		return err
	}
	defer dir.Close()
	list, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer list.Close()
	if prefix != "" {
		prefix += "/"
	}
	for {
		// Enumerate in batches. Explicit Lstat surfaces entries that disappear
		// between the directory listing and opening the file.
		names, err := list.Readdirnames(128)
		if err != nil && err != io.EOF {
			return err
		}
		for _, child := range names {
			if err := s.entry(ctx, dir, child, prefix+child, depth+1); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
	}
}

func (s *localScan) file(parent *os.Root, name, rel string, info os.FileInfo) error {
	if len(s.input.Files) >= unified.MaxFiles || info.Size() < 0 || info.Size() > int64(unified.MaxBytes-s.size) {
		return unified.ErrTooLarge
	}
	f, err := parent.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return errLocalChanged
	}
	// Probe one byte past the stat size, as for untracked Git files.
	data := make([]byte, info.Size()+1)
	n, err := io.ReadFull(f, data)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	if n != len(data)-1 {
		return errLocalChanged
	}
	s.input.Files = append(s.input.Files, Entry{Path: rel, Data: data[:n:n]})
	s.size += n
	return nil
}
