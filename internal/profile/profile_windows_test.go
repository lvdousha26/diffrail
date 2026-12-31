package profile

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func isolate(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	if dir, err := os.UserCacheDir(); err != nil || dir != base {
		t.Fatal("profile test is not isolated")
	}
	return filepath.Join(base, "Diffrail", filename)
}

func sample() Profile {
	return Profile{ID: rand.Text(), BaseURL: "https://example.invalid/v1", Model: "测试-" + rand.Text(), Key: rand.Text()}
}

func expect(t *testing.T, want Profile) {
	t.Helper()
	if got, err := Load(); err != nil || got != want {
		t.Fatalf("profile mismatch, error: %v", err)
	}
}

func TestSaveReplaceDelete(t *testing.T) {
	path := isolate(t)
	expect(t, Profile{})
	if err := Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("read or delete created storage")
	}
	p := sample()
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	expect(t, p)
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		t.Fatal("missing encrypted file")
	}
	for _, field := range []string{p.ID, p.BaseURL, p.Model, p.Key} {
		if bytes.Contains(raw, []byte(field)) {
			t.Fatal("plaintext in protected file")
		}
	}
	if b, err := json.Marshal(p); err != nil || string(b) != "{}" {
		t.Fatal("profile can leak via JSON")
	}
	next := Profile{ID: rand.Text(), BaseURL: "http://localhost:12345", Model: "local"}
	if err := Save(next); err != nil {
		t.Fatal(err)
	}
	expect(t, next)
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Fatal("unexpected files after replacement")
	}
	if err := Delete(); err != nil {
		t.Fatal(err)
	}
	expect(t, Profile{})
	if err := Delete(); err != nil {
		t.Fatal(err)
	}
}

func TestStartupGrant(t *testing.T) {
	path := isolate(t)
	marker := filepath.Join(filepath.Dir(path), startupFile)
	p := sample()
	if HasStartup() || StartupFor(p.ID) || SetStartup("", true) == nil {
		t.Fatal("missing profile provided startup authorization")
	}
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	if err := SetStartup(p.ID, true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(marker)
	if err != nil || bytes.Contains(raw, []byte(p.ID)) || !HasStartup() || !StartupFor(p.ID) || StartupFor("") {
		t.Fatal("invalid protected startup marker")
	}
	next := sample()
	if err := Save(next); err != nil || StartupFor(next.ID) {
		t.Fatal("grant followed a replacement by an older viewer")
	}
	wrongKind, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{nil, []byte(startupPrefix + next.ID), raw[:len(raw)/2], wrongKind} {
		if err := os.WriteFile(marker, data, 0600); err != nil {
			t.Fatal(err)
		}
		if StartupFor(next.ID) || StartupFor(p.ID) {
			t.Fatal("malformed record authorized startup")
		}
		expect(t, next)
	}
	if err := Delete(); err != nil || HasStartup() {
		t.Fatal("startup marker was not removed with the profile")
	}
}

func TestRejectInvalidStorage(t *testing.T) {
	path := isolate(t)
	p := sample()
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	invalid := p
	invalid.Key = strings.Repeat("x", maxBytes+1)
	if Save(invalid) == nil || Save(Profile{}) == nil {
		t.Fatal("saved invalid input")
	}
	expect(t, p)
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	bad, err := transform([]byte("[]"), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{nil, []byte(p.Key), blob[:len(blob)/2], bad, make([]byte, maxBytes+1)} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := Load(); err != errUnavailable || got != (Profile{}) {
			t.Fatal("bad file was not rejected safely")
		}
	}
	if err := Delete(); err != nil {
		t.Fatal(err)
	}
	expect(t, Profile{})
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	assertRefused(t)
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("deleted unrelated directory")
	}
}

func assertRefused(t *testing.T) {
	t.Helper()
	if _, err := Load(); err == nil || Save(sample()) == nil || Delete() == nil {
		t.Fatal("unexpected access to invalid profile path")
	}
}

func TestRefuseLinks(t *testing.T) {
	for _, name := range []string{"directory", "file"} {
		t.Run(name, func(t *testing.T) {
			path := isolate(t)
			target := t.TempDir()
			if name == "directory" {
				path = filepath.Dir(path)
			} else {
				if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(target, "unrelated")
				if err := os.WriteFile(target, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(target, path); err != nil {
				// Standard user accounts can normally create junctions instead.
				if name == "file" {
					target = filepath.Dir(target)
				}
				shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
				cmd := exec.CommandContext(t.Context(), shell, "-NoProfile", "-NonInteractive", "-Command",
					"New-Item -Type Junction -Path $env:PROFILE_LINK -Target $env:PROFILE_TARGET -ErrorAction Stop")
				cmd.Env = append(os.Environ(), "PROFILE_LINK="+path, "PROFILE_TARGET="+target)
				if err := cmd.Run(); err != nil {
					t.Skipf("neither symlinks nor junctions available: %v", err)
				}
			}
			assertRefused(t)
			if linked, err := os.Readlink(path); err != nil || linked != target {
				t.Fatal("link changed")
			}
		})
	}
}
