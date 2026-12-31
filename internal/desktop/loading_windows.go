//go:build amd64 || arm64

package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var gdi = windows.NewLazySystemDLL("gdi32.dll")

func (w *window) showLoading() {
	show.Call(w.hwnd, windows.SW_SHOW)
	// The first ShowWindow honors a launcher's hidden STARTUPINFO.
	if visible, _, _ := user.NewProc("IsWindowVisible").Call(w.hwnd); visible == 0 {
		show.Call(w.hwnd, windows.SW_SHOW)
	}
	user.NewProc("UpdateWindow").Call(w.hwnd)
}

func loadingBackground() uintptr {
	// Match --rail-bg in style.css. GDI stores colors as 0x00BBGGRR.
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err == nil {
		defer key.Close()
		if light, _, err := key.GetIntegerValue("AppsUseLightTheme"); err == nil && light == 0 {
			return 0x1a1514
		}
	}
	return 0xfbf9f8
}

// WM_ERASEBKGND supplies a temporary, clipped DC. Use the shared class
// icon and a stock brush, so no splash window, bitmap or timer is needed.
func (w *window) paintLoading(hwnd, dc uintptr) uintptr {
	var r windows.Rect
	if ok, _, _ := getBounds.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return 0
	}
	brush, _, _ := gdi.NewProc("GetStockObject").Call(18) // DC_BRUSH
	colour := gdi.NewProc("SetDCBrushColor")
	prev, _, _ := colour.Call(dc, w.background)
	ok, _, _ := user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&r)), brush)
	colour.Call(dc, prev)
	if w.icon != 0 {
		size, _, _ := user.NewProc("GetSystemMetrics").Call(11) // SM_CXICON
		x, y := (r.Right-int32(size))/2, (r.Bottom-int32(size))/2
		user.NewProc("DrawIconEx").Call(dc, uintptr(x), uintptr(y), w.icon, size, size, 0, 0, 3) // DI_NORMAL
	}
	return ok
}
