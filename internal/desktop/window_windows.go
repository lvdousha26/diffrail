//go:build amd64 || arm64

// Package desktop hosts Diffrail in a single Windows WebView2 window.
package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const Supported = true

var (
	user        = windows.NewLazySystemDLL("user32.dll")
	post        = user.NewProc("PostMessageW")
	show        = user.NewProc("ShowWindow")
	defaultProc = user.NewProc("DefWindowProcW")
	getBounds   = user.NewProc("GetClientRect")
)

type windowClass struct {
	style                    uint32
	proc                     uintptr
	classExtra, windowExtra  int32
	instance                 windows.Handle
	icon, cursor, background uintptr
	menu, name               *uint16
}

type message struct {
	window         uintptr
	id             uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

type window struct {
	hwnd                      uintptr
	url                       string
	controller, view, denied  *object
	ready, closing, minimized bool
	icon, background          uintptr
	releaseIcons              func()
	err                       error
}

const (
	wmClose       = 0x0010
	wmExit        = 0x8001 // Private message, processed outside nested COM callbacks.
	wmConfirmExit = 0x8002
)

// Run pumps the STA until the user closes the window. A startup error is
// returned to the caller so the normal browser launcher can take over.
func Run(ctx context.Context, url, dir string) error {
	version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil || version == "" || strings.Contains(version, " ") {
		return errors.New("WebView2 Runtime not found")
	}
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		return errors.New("no user cache directory")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != windows.Errno(1) {
		return err
	}
	defer windows.CoUninitialize()

	w := &window{url: url}
	if err := w.create(dir); err != nil {
		return err
	}
	defer w.destroy()
	hwnd := w.hwnd
	cancel := context.AfterFunc(ctx, func() { post.Call(hwnd, wmClose, 0, 0) })
	defer cancel()
	w.showLoading()
	// Keep the loading window cancellable if the runtime never calls back.
	if ok, _, err := user.NewProc("SetTimer").Call(hwnd, 1, 15000, 0); ok == 0 {
		return err
	}
	if err := webviewloader.CreateCoreWebView2EnvironmentWithOptions(w,
		webviewloader.WithUserDataFolder(filepath.Join(cache, "Diffrail", "WebView2"))); err != nil {
		return err
	}

	get := user.NewProc("GetMessageW")
	translate := user.NewProc("TranslateMessage")
	dispatch := user.NewProc("DispatchMessageW")
	var msg message
	for {
		ret, _, err := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) == -1 {
			return err
		}
		if ret == 0 || msg.window == hwnd && msg.id == wmExit {
			return w.err
		}
		if msg.window == hwnd && msg.id == wmConfirmExit {
			if confirmUnknownDraft(hwnd) {
				return nil
			}
			w.closing = false
			continue
		}
		translate.Call(uintptr(unsafe.Pointer(&msg)))
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (w *window) create(dir string) error {
	aware := user.NewProc("SetProcessDpiAwarenessContext")
	if aware.Find() == nil {
		aware.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	}
	name := windows.StringToUTF16Ptr("Diffrail")
	// Redraw the centered loading mark if resized before navigation.
	class := windowClass{name: name, proc: windows.NewCallback(w.handle), style: 3} // CS_HREDRAW | CS_VREDRAW
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &class.instance); err != nil {
		return err
	}
	class.cursor, _, _ = user.NewProc("LoadCursorW").Call(0, 32512) // IDC_ARROW
	class.icon = appIcon(class.instance)
	w.icon, w.background = class.icon, loadingBackground()
	if atom, _, err := user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return err
	}
	title := "Diffrail"
	if base := filepath.Base(dir); base != "Diffrail" && base != "." {
		title += " — " + base
	}
	caption, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return err
	}
	var area windows.Rect
	if ok, _, err := user.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&area)), 0); ok == 0 {
		return err
	}
	dx, dy := (area.Right-area.Left)/24, (area.Bottom-area.Top)/24
	const style = 0x00cf0000 | 0x02000000 // WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(caption)), style,
		uintptr(area.Left+dx), uintptr(area.Top+dy), uintptr(area.Right-area.Left-2*dx), uintptr(area.Bottom-area.Top-2*dy),
		0, 0, uintptr(class.instance), 0)
	if hwnd == 0 {
		return err
	}
	w.hwnd = hwnd
	w.releaseIcons = setWindowIcons(hwnd, class.instance)
	return nil
}

func (w *window) destroy() {
	w.closing, w.ready = true, false
	controller, view := w.controller, w.view
	w.controller, w.view = nil, nil
	if controller != nil {
		controller.call(closeController)
		controller.release()
	}
	if view != nil {
		view.release()
	}
	if w.denied != nil {
		w.denied.release()
		w.denied = nil
	}
	user.NewProc("DestroyWindow").Call(w.hwnd)
	if w.releaseIcons != nil {
		w.releaseIcons()
	}
	w.hwnd = 0
}

func (w *window) handle(hwnd, msg, a, b uintptr) uintptr {
	switch msg {
	case 0x0014: // WM_ERASEBKGND
		if !w.ready {
			return w.paintLoading(hwnd, a)
		}
	case wmClose:
		if !w.ready {
			w.closing = true
			post.Call(hwnd, wmExit, 0, 0)
		} else if !w.closing {
			w.closing = true
			if w.checkDraft() != nil {
				post.Call(hwnd, wmConfirmExit, 0, 0)
			}
		}
		return 0
	case 0x0113: // WM_TIMER
		if a == 1 && !w.ready && !w.closing {
			w.fail(errors.New("WebView2 initialization timed out"))
		}
		return 0
	case 0x0005: // WM_SIZE
		w.minimized = a == 1 // SIZE_MINIMIZED
		if w.ready {
			if w.minimized {
				w.controller.call(putVisible, 0)
			} else {
				w.resize()
				w.controller.call(putVisible, 1)
			}
		}
		return 0
	case 0x0003: // WM_MOVE
		if w.controller != nil {
			w.controller.call(notifyMoved)
		}
	case 0x0007: // WM_SETFOCUS
		if w.ready {
			w.controller.call(moveFocus, 0)
		}
	}
	result, _, _ := defaultProc.Call(hwnd, msg, a, b)
	return result
}

// Run outside the COM callback. A failed check or failed dialog must never
// be treated as permission to discard edits.
func confirmUnknownDraft(hwnd uintptr) bool {
	language, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	text := "Unable to check for unsaved edits. Quit anyway?"
	if language&0x3ff == 4 { // LANG_CHINESE
		text = "无法检查是否有未保存的修改。仍要退出吗？"
	}
	const idYes = 6
	choice, err := windows.MessageBox(windows.HWND(hwnd), windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr("Diffrail"),
		windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2)
	return err == nil && choice == idYes
}

func (w *window) resize() error {
	var rect windows.Rect
	if ok, _, err := getBounds.Call(w.hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
		return err
	}
	if runtime.GOARCH == "arm64" {
		pair := *(*[2]uintptr)(unsafe.Pointer(&rect))
		return w.controller.call(putBounds, pair[0], pair[1])
	}
	return w.controller.call(putBounds, uintptr(unsafe.Pointer(&rect)))
}

func (w *window) fail(err error) {
	if w.closing || w.hwnd == 0 {
		return
	}
	w.err = err
	post.Call(w.hwnd, wmExit, 0, 0)
}
