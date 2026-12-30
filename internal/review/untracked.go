package review

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

func openWorkFile(root *os.Root, path string, info os.FileInfo) (*os.File, error) {
	if !info.Mode().IsRegular() {
		return nil, ErrNotText
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		f.Close()
		return nil, ErrStale
	}
	return f, nil
}

func readWorkFile(root *os.Root, path string, info os.FileInfo) ([]byte, error) {
	if info.Size() > maxPatch {
		return nil, ErrTooLarge
	}
	f, err := openWorkFile(root, path, info)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Allow one extra byte to catch a file growing while it is read.
	data := make([]byte, info.Size()+1)
	n, err := io.ReadFull(f, data)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	if n != len(data)-1 {
		return nil, errors.New("file changed while reading")
	}
	return data[:n], nil
}

func newFileStats(data []byte) (lines int, binary bool) {
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return 0, true
	}
	lines = bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return lines, false
}

func workFileMode(mode os.FileMode) string {
	if mode&0111 != 0 {
		return "100755"
	}
	return "100644"
}

// Git's quoted pathname syntax accepts three-digit octal escapes.
func patchName(name string) string {
	escape := func(r rune) bool { return r < ' ' || r == 127 || r == '"' || r == '\\' }
	if strings.IndexFunc(name, escape) < 0 {
		return name
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range name {
		if escape(r) {
			fmt.Fprintf(&b, "\\%03o", r)
		} else {
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Root confines external links, but still permits an alias to .git
// inside the tree. Reject any parent replaced by a link since Scan.
func checkParents(root *os.Root, name string) error {
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		parent, err := root.Lstat(dir)
		if err != nil || parent.Mode().Type() != os.ModeDir {
			return errors.New("invalid parent directory")
		}
	}
	return nil
}

// An untracked patch contains only additions. Build it from a confined file
// handle instead of passing a second, potentially changed path to --no-index.
func (r *Repo) newFilePatch(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(r.Dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if err := checkParents(root, name); err != nil {
		return "", err
	}
	data, err := readWorkFile(root, name, info)
	if err != nil {
		return "", err
	}
	mode := workFileMode(info.Mode())
	var b strings.Builder
	dest := patchName("b/" + name)
	fmt.Fprintf(&b, "diff --git %s %s\nnew file mode %s\n", patchName("a/"+name), dest, mode)
	lines, binary := newFileStats(data)
	if binary {
		fmt.Fprintf(&b, "Binary files /dev/null and %s differ\n", dest)
	} else if lines != 0 {
		fmt.Fprintf(&b, "--- /dev/null\n+++ %s\n@@ -0,0 +1,%d @@\n", dest, lines)
		if b.Len()+len(data)+lines > maxPatch {
			return "", ErrTooLarge
		}
		b.Grow(len(data) + lines)
		for line := range bytes.SplitAfterSeq(data, []byte{'\n'}) {
			if len(line) > 0 {
				b.WriteByte('+')
				b.Write(line)
			}
		}
		if data[len(data)-1] != '\n' {
			b.WriteString("\n" + noNewlineMarker)
		}
	}
	if b.Len() > maxPatch {
		return "", ErrTooLarge
	}
	return b.String(), nil
}
