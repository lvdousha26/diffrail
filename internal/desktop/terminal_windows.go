//go:build amd64 || arm64

package desktop

import (
	"os"

	"golang.org/x/sys/windows"
)

// A GUI-subsystem executable has no console when opened from Explorer.
// Leave redirected I/O (including DSH pipes) untouched. For the browser
// fallback a console also provides a visible way to stop the local server.
func AttachTerminal(create bool) {
	if os.Stdout.Fd() != 0 && os.Stdout.Fd() != ^uintptr(0) {
		return
	}
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	ok, _, _ := kernel.NewProc("AttachConsole").Call(0xffffffff) // ATTACH_PARENT_PROCESS
	if ok == 0 && create {
		ok, _, _ = kernel.NewProc("AllocConsole").Call()
	}
	if ok == 0 {
		return
	}
	if out, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE); err == nil {
		os.Stdout = os.NewFile(uintptr(out), "/dev/stdout")
	}
	if out, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE); err == nil {
		os.Stderr = os.NewFile(uintptr(out), "/dev/stderr")
	}
}

func ShowError(err error) {
	windows.MessageBox(0, windows.StringToUTF16Ptr(err.Error()), windows.StringToUTF16Ptr("Diffrail"), windows.MB_ICONERROR)
}
