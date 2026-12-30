package edit

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
)

// Junctions are available even when Windows disallows creating symlinks.
func TestRejectJunction(t *testing.T) {
	dir := t.TempDir()
	target := t.TempDir()
	file := filepath.Join(target, "file")
	write(t, file, "actual")
	t.Setenv("DIFFRAIL_TEST_TARGET", target)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"New-Item -ItemType Junction -Path alias -Target $env:DIFFRAIL_TEST_TARGET -ErrorAction Stop")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("junction creation unavailable: %v, %s", err, out)
	}
	if _, err := Read(dir, "alias/file"); !errors.Is(err, errType) {
		t.Errorf("read via junction: %v", err)
	}
	if _, err := Save(dir, "alias/file", version("actual"), "overwrite"); !errors.Is(err, ErrConflict) {
		t.Errorf("save via junction: %v", err)
	}
	checkDisk(t, file, "actual")
}
