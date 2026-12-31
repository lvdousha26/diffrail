package profile

import (
	"runtime"

	"golang.org/x/sys/windows"
)

// Lock serializes a profile's read-check-write cycle across standalone and
// DSH processes, including other logon sessions of the same Windows user.
// The caller must defer unlock on the same goroutine.
func Lock() (unlock func(), err error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, errUnavailable
	}
	sid := user.User.Sid.String()
	if sid == "" {
		return nil, errUnavailable
	}
	return lockNamed(`Global\Diffrail.ModelSettings.`+sid, 3000)
}

func lockNamed(name string, waitMS uint32) (func(), error) {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, errUnavailable
	}
	h, err := windows.CreateMutex(nil, false, ptr)
	if h == 0 || err != nil && err != windows.ERROR_ALREADY_EXISTS {
		return nil, errUnavailable
	}
	// Win32 mutex ownership belongs to the waiting OS thread. A previous
	// owner may have died, in which case the caller still reloads the record.
	runtime.LockOSThread()
	status, err := windows.WaitForSingleObject(h, waitMS)
	if err != nil || status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED {
		windows.CloseHandle(h)
		runtime.UnlockOSThread()
		return nil, errUnavailable
	}
	return func() {
		windows.ReleaseMutex(h)
		windows.CloseHandle(h)
		runtime.UnlockOSThread()
	}, nil
}
