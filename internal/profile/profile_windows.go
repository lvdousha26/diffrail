package profile

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	Supported   = true
	filename    = "model.dpapi"
	startupFile = "startup.dpapi"
	maxBytes    = 64 << 10
)

// Protect each record with user-scoped DPAPI. The extra input
// identifies this record format, so unrelated DPAPI blobs cannot be loaded.
func transform(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxBytes {
		return nil, errUnavailable
	}
	entropy := []byte("Diffrail/model/v1")
	context := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, &context, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &context, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil || out.Data == nil {
		return nil, errUnavailable
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if out.Size == 0 || out.Size > maxBytes {
		return nil, errUnavailable
	}
	buf := unsafe.Slice(out.Data, out.Size)
	defer clear(buf)
	return slices.Clone(buf), nil
}

// Only a regular file in our own directory may be read, replaced or removed.
func openStore(name string, create bool) (*os.Root, os.FileInfo, error) {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) || len(filepath.VolumeName(base)) != 2 {
		return nil, nil, errUnavailable
	}
	dir := filepath.Join(base, "Diffrail")
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, nil, errUnavailable
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode().Type() != os.ModeDir {
		return nil, nil, errUnavailable
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, errUnavailable
	}
	if actual, err := root.Stat("."); err != nil || !os.SameFile(info, actual) {
		root.Close()
		return nil, nil, errUnavailable
	}
	entry, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return root, nil, nil
	}
	if err != nil || !entry.Mode().IsRegular() {
		root.Close()
		return nil, nil, errUnavailable
	}
	return root, entry, nil
}

// Load treats absence as a fresh installation. Broken records remain
// distinguishable so the user can deliberately remove or replace them.
func Load() (Profile, error) {
	plain, err := readRecord(filename)
	if err != nil || plain == nil {
		return Profile{}, err
	}
	defer clear(plain)
	var fields []string
	if json.Unmarshal(plain, &fields) != nil || len(fields) != 4 || fields[0] == "" || fields[1] == "" || fields[2] == "" {
		return Profile{}, errUnavailable
	}
	return Profile{ID: fields[0], BaseURL: fields[1], Model: fields[2], Key: fields[3]}, nil
}

func readRecord(name string) ([]byte, error) {
	root, info, err := openStore(name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errUnavailable
	}
	defer root.Close()
	if info == nil {
		return nil, nil
	}
	if info.Size() <= 0 || info.Size() > maxBytes {
		return nil, errUnavailable
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, errUnavailable
	}
	defer f.Close()
	if actual, err := f.Stat(); err != nil || !os.SameFile(info, actual) {
		return nil, errUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, errUnavailable
	}
	return transform(data, false)
}

// Save replaces the previous record only once the ciphertext has been
// written and flushed. No plaintext is ever staged on disk.
func Save(p Profile) error {
	if p.ID == "" || p.BaseURL == "" || p.Model == "" {
		return errUnavailable
	}
	plain, err := json.Marshal([]string{p.ID, p.BaseURL, p.Model, p.Key})
	if err != nil {
		return errUnavailable
	}
	return writeRecord(filename, plain)
}

func writeRecord(name string, plain []byte) error {
	data, err := transform(plain, true)
	clear(plain)
	if err != nil {
		return errUnavailable
	}
	root, _, err := openStore(name, true)
	if err != nil {
		return errUnavailable
	}
	defer root.Close()
	temp := name + "." + rand.Text() + ".tmp"
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errUnavailable
	}
	defer root.Remove(temp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return errUnavailable
	}
	if err = root.Rename(temp, name); err != nil {
		return errUnavailable
	}
	return nil
}

func Delete() error {
	return errors.Join(removeRecord(startupFile), removeRecord(filename))
}

func removeRecord(name string) error {
	root, info, err := openStore(name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errUnavailable
	}
	defer root.Close()
	if info != nil {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return errUnavailable
		}
	}
	return nil
}

// HasStartup is only a cheap hint for the narrow viewer. A stale or
// unreadable marker is never enough to authorize a provider request.
func HasStartup() bool {
	root, info, err := openStore(startupFile, false)
	if err != nil {
		return false
	}
	defer root.Close()
	return info != nil && info.Size() > 0 && info.Size() <= maxBytes
}

// Keep the four-field model record compatible with older viewers. An
// explicit grant names one opaque profile revision, never an endpoint.
const startupPrefix = "Diffrail/autoOpen/v1:"

func StartupFor(id string) bool {
	if id == "" {
		return false
	}
	b, err := readRecord(startupFile)
	defer clear(b)
	return err == nil && string(b) == startupPrefix+id
}

// Callers hold the cross-process profile lock across the ID check and write.
func SetStartup(id string, enabled bool) error {
	if !enabled {
		return removeRecord(startupFile)
	}
	if id == "" {
		return errUnavailable
	}
	return writeRecord(startupFile, []byte(startupPrefix+id))
}
