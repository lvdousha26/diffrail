//go:build amd64 || arm64

package desktop

import "golang.org/x/sys/windows"

// Only regenerate after changing web/mark.svg. Ordinary builds use the
// checked-in resource objects, with no Node or LLVM runtime dependency.
//go:generate node make-icon.cjs

const iconResource = 1

// LoadIcon returns a shared handle owned by the executable's module.
func appIcon(instance windows.Handle) uintptr {
	icon, _, _ := user.NewProc("LoadIconW").Call(uintptr(instance), iconResource)
	return icon
}

func setWindowIcons(hwnd uintptr, instance windows.Handle) func() {
	const (
		wmSetIcon  = 0x0080
		imageIcon  = 1
		smCXSmIcon = 49
	)
	send := user.NewProc("SendMessageW")
	if big := appIcon(instance); big != 0 {
		send.Call(hwnd, wmSetIcon, 1, big)
	}
	// A shared lookup can reuse the large icon regardless of the requested
	// size. Give the title bar its own handle and release it after teardown.
	size, _, _ := user.NewProc("GetSystemMetrics").Call(smCXSmIcon)
	small, _, _ := user.NewProc("LoadImageW").Call(uintptr(instance), iconResource, imageIcon, size, size, 0)
	if small == 0 {
		return nil
	}
	send.Call(hwnd, wmSetIcon, 0, small)
	return func() { user.NewProc("DestroyIcon").Call(small) }
}
