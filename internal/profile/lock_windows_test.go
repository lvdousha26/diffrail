package profile

import (
	"crypto/rand"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCrossProcessLock(t *testing.T) {
	const prefix = `Global\Diffrail.Test.`
	if id := os.Getenv("DIFFRAIL_TEST_MUTEX"); id != "" {
		// The second child deliberately exits as the owner of this test mutex.
		_, err := lockNamed(prefix+id, 50)
		if (err == nil) != (os.Getenv("DIFFRAIL_TEST_OWNER") == "yes") {
			t.Fatal("unexpected lock acquisition")
		}
		return
	}

	id := rand.Text()
	name := prefix + id
	// Keep the object alive while its owner exits, exercising WAIT_ABANDONED.
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	keep, err := windows.CreateMutex(nil, false, ptr)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(keep)
	child := func(owner string) error {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCrossProcessLock$")
		cmd.Env = append(os.Environ(), "DIFFRAIL_TEST_MUTEX="+id, "DIFFRAIL_TEST_OWNER="+owner)
		return cmd.Run()
	}
	unlock, err := lockNamed(name, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = child("no")
	unlock()
	if err != nil {
		t.Fatalf("contending process failed: %v", err)
	}
	if err := child("yes"); err != nil {
		t.Fatalf("next owner failed: %v", err)
	}
	unlock, err = lockNamed(name, 0)
	if err != nil {
		t.Fatal("could not recover abandoned mutex")
	}
	unlock()
}
