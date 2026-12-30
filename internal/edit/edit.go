// Package edit reads and replaces existing UTF-8 files in a worktree.
package edit

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	maxBytes = 2 << 20
	bom      = "\uFEFF"
)

var (
	// ErrConflict means the caller must reload before trying to save again.
	ErrConflict = errors.New("file changed on disk")
	errPath     = errors.New("invalid worktree path")
	errType     = errors.New("only regular files can be edited")
	errSize     = errors.New("file exceeds the 2 MiB editing limit")
	errText     = errors.New("only UTF-8 text can be edited")
	errEOL      = errors.New("mixed or unsupported line endings")
	saveMu      sync.Mutex
)

// Document holds LF-normalized text, including any final newline. Version
// identifies the exact bytes on disk, including the BOM and line endings.
type Document struct {
	Text    string `json:"text"`
	Version string `json:"version"`
	EOL     string `json:"eol"`
}

// Read accepts a slash-separated path relative to the worktree root.
func Read(dir, path string) (Document, error) {
	parent, name, err := openParent(dir, path)
	if err != nil {
		return Document{}, err
	}
	defer parent.Close()
	raw, _, err := readFile(parent, name)
	if err != nil {
		return Document{}, err
	}
	return decode(raw, "")
}

// Save serializes edits in this process and rechecks the source after syncing
// the new file. An external writer can still race the final check and rename.
func Save(dir, path, expectedVersion, text string) (Document, error) {
	saveMu.Lock()
	defer saveMu.Unlock()

	if len(expectedVersion) != sha256.Size*2 {
		return Document{}, ErrConflict
	}
	parent, name, err := openParent(dir, path)
	if err != nil {
		return Document{}, saveError(err)
	}
	defer parent.Close()
	raw, info, err := readFile(parent, name)
	if err != nil {
		return Document{}, saveError(err)
	}
	doc, err := decode(raw, expectedVersion)
	if err != nil {
		return Document{}, err
	}
	if text == doc.Text {
		return doc, nil
	}
	if info.Mode().Perm()&0222 == 0 {
		return Document{}, errors.New("file is read-only")
	}
	if err := validateText(text); err != nil {
		return Document{}, err
	}
	if doc.EOL == "CRLF" {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if strings.HasPrefix(raw, bom) {
		text = bom + text
	}
	if len(text) > maxBytes {
		return Document{}, errSize
	}
	if err := replace(parent, name, info, raw, text); err != nil {
		return Document{}, saveError(err)
	}
	return decode(text, "")
}

func saveError(err error) error {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errType) || errors.Is(err, errSize) {
		return ErrConflict
	}
	return err
}

// Open each directory by handle. Root confines all operations to its tree,
// but normally allows links inside that tree, including links into .git.
func openParent(dir, path string) (*os.Root, string, error) {
	if _, err := filepath.Localize(path); err != nil || path == "." || strings.ContainsAny(path, "\x00\\:") {
		return nil, "", errPath
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		clean := strings.TrimRight(part, " .")
		if strings.EqualFold(clean, ".git") || strings.EqualFold(clean, "git~1") {
			return nil, "", errPath
		}
	}

	root, err := openDir(nil, dir)
	if err != nil {
		return nil, "", err
	}
	for _, part := range parts[:len(parts)-1] {
		child, err := openDir(root, part)
		root.Close()
		if err != nil {
			return nil, "", err
		}
		root = child
	}
	return root, parts[len(parts)-1], nil
}

func openDir(parent *os.Root, name string) (*os.Root, error) {
	lstat, open := os.Lstat, os.OpenRoot
	if parent != nil {
		lstat, open = parent.Lstat, parent.OpenRoot
	}
	info, err := lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode().Type() != os.ModeDir {
		return nil, errType
	}
	child, err := open(name)
	if err != nil {
		return nil, err
	}
	actual, err := child.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		child.Close()
		return nil, ErrConflict
	}
	return child, nil
}

func readFile(parent *os.Root, name string) (string, os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errType
	}
	if info.Size() > maxBytes {
		return "", nil, errSize
	}
	f, err := parent.Open(name)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return "", nil, ErrConflict
	}
	var data strings.Builder
	data.Grow(int(info.Size()))
	if _, err := io.Copy(&data, io.LimitReader(f, maxBytes+1)); err != nil {
		return "", nil, err
	}
	if data.Len() > maxBytes {
		return "", nil, errSize
	}
	return data.String(), actual, nil
}

func version(raw string) string {
	hash := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(hash[:])
}

func decode(raw, expected string) (Document, error) {
	id := version(raw)
	if expected != "" && expected != id {
		return Document{}, ErrConflict
	}
	text := strings.TrimPrefix(raw, bom)
	eol := "LF"
	if count := strings.Count(text, "\r\n"); count > 0 {
		if strings.Count(text, "\n") != count {
			return Document{}, errEOL
		}
		eol = "CRLF"
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	if err := validateText(text); err != nil {
		return Document{}, err
	}
	return Document{Text: text, Version: id, EOL: eol}, nil
}

func validateText(text string) error {
	switch {
	case len(text) > maxBytes:
		return errSize
	case !utf8.ValidString(text) || strings.ContainsRune(text, 0):
		return errText
	case strings.ContainsRune(text, '\r'):
		return errEOL
	}
	return nil
}

func replace(parent *os.Root, name string, info os.FileInfo, before, after string) (err error) {
	tmp := ".diffrail-" + rand.Text() + ".tmp"
	f, err := parent.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, parent.Remove(tmp))
		}
	}()
	if _, err = f.WriteString(after); err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	current, actual, err := readFile(parent, name)
	if err != nil {
		return err
	}
	if current != before || !os.SameFile(info, actual) || info.Mode() != actual.Mode() {
		return ErrConflict
	}
	return parent.Rename(tmp, name)
}
