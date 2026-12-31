//go:build amd64 || arm64

package desktop

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// Use the Go WebView2 loader and COM bridge without a script-to-native RPC
// layer. These are the Win32 WebView2.idl vtable slots, including IUnknown.
// On Windows x64/ARM64, the 16-byte RECT passed to put_Bounds is indirect
// on x64 only. ARM64 passes that small aggregate in consecutive registers.
type object struct{ table *[58]uintptr }

const (
	// ICoreWebView2Environment / Environment10 / ControllerOptions
	createResponse   = 4
	createOptions    = 20
	createController = 21
	putPrivate       = 6
	// ICoreWebView2Controller
	putVisible      = 4
	putBounds       = 6
	moveFocus       = 12
	notifyMoved     = 23
	closeController = 24
	getView         = 25
	// ICoreWebView2
	getSettings          = 3
	navigate             = 5
	addStarting          = 7
	addCompleted         = 15
	executeScript        = 29
	addNewWindow         = 44
	addResourceRequested = 55
	addResourceFilter    = 57
	// ICoreWebView2Settings
	putWebMessages = 6
	putStatusBar   = 10
	putDevTools    = 12
	putHostObjects = 16
	// ICoreWebView2NavigationStartingEventArgs
	getURI    = 3
	putCancel = 8
	// ICoreWebView2NavigationCompletedEventArgs / NewWindowRequestedEventArgs
	getSuccess = 3
	putHandled = 6
	// ICoreWebView2WebResourceRequestedEventArgs
	getRequest  = 3
	putResponse = 5
)

//go:uintptrescapes
func (obj *object) call(slot int, args ...uintptr) error {
	params := append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)
	hr, _, _ := syscall.SyscallN(obj.table[slot], params...)
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}

func (obj *object) release() {
	combridge.IUnknownFromPointer(unsafe.Pointer(obj)).Release()
}

// COM keeps its own references to asynchronous handlers. combridge pins
// their Go receivers while the system holds any reference.
type controllerHandler interface{ created(uintptr, *object) }
type navigationHandler interface{ starting(*object) }
type loadedHandler interface{ loaded(*object) }
type popupHandler interface{ popup(*object) }
type resourceHandler interface{ document(*object) }
type closeHandler interface{ checked(uintptr, *uint16) }

func init() {
	combridge.RegisterVTable[combridge.IUnknown, controllerHandler]("{6C4819F3-C9B7-4260-8127-C9F5BDE7F68C}",
		func(self, code uintptr, controller *object) uintptr {
			combridge.Resolve[controllerHandler](self).created(code, controller)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, navigationHandler]("{9ADBE429-F36D-432B-9DDC-F8881FBD76E3}",
		func(self, _ uintptr, args *object) uintptr {
			combridge.Resolve[navigationHandler](self).starting(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, loadedHandler]("{D33A35BF-1C49-4F98-93AB-006E0533FE1C}",
		func(self, _ uintptr, args *object) uintptr {
			combridge.Resolve[loadedHandler](self).loaded(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, popupHandler]("{D4C185FE-C81C-4989-97AF-2D3FA7AB5651}",
		func(self, _ uintptr, args *object) uintptr {
			combridge.Resolve[popupHandler](self).popup(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, resourceHandler]("{AB00B74C-15F1-4646-80E8-E76341D25D71}",
		func(self, _ uintptr, args *object) uintptr {
			combridge.Resolve[resourceHandler](self).document(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, closeHandler]("{49511172-CC67-4BCA-9923-137112F4C4CC}",
		func(self, code uintptr, result *uint16) uintptr {
			combridge.Resolve[closeHandler](self).checked(code, result)
			return 0
		})
}

func (w *window) EnvironmentCompleted(code webviewloader.HRESULT, env *webviewloader.ICoreWebView2Environment) webviewloader.HRESULT {
	if w.closing || w.hwnd == 0 {
		return 0
	}
	if code < 0 || env == nil {
		w.fail(errors.New("cannot initialize WebView2"))
		return 0
	}
	if err := w.openPrivate(env); err != nil {
		w.fail(err)
	}
	return 0
}

func (w *window) openPrivate(env *webviewloader.ICoreWebView2Environment) error {
	base := (*object)(unsafe.Pointer(env))
	if err := base.call(createResponse, 0, 403, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Forbidden"))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(""))), uintptr(unsafe.Pointer(&w.denied))); err != nil {
		return err
	}
	iid, err := windows.GUIDFromString("{EE0EB9DF-6F12-46CE-B53F-3F47B9C928E0}")
	if err != nil {
		return err
	}
	var newer *combridge.IUnknownImpl
	if err := env.QueryInterface(&iid, &newer); err != nil {
		return errors.New("WebView2 lacks private profiles")
	}
	defer newer.Release()
	e := (*object)(unsafe.Pointer(newer))
	var options *object
	if err := e.call(createOptions, uintptr(unsafe.Pointer(&options))); err != nil {
		return err
	}
	defer options.release()
	if err := options.call(putPrivate, 1); err != nil {
		return err
	}
	handler := combridge.New[controllerHandler](w)
	defer handler.Close()
	return e.call(createController, w.hwnd, uintptr(unsafe.Pointer(options)), handler.Ref())
}

func (w *window) created(code uintptr, controller *object) {
	if w.closing || w.hwnd == 0 {
		return
	}
	if int32(code) < 0 || controller == nil {
		w.fail(errors.New("cannot create WebView2 controller"))
		return
	}
	combridge.IUnknownFromPointer(unsafe.Pointer(controller)).AddRef()
	w.controller = controller
	if err := w.configure(); err != nil {
		w.fail(err)
	}
}

func (w *window) configure() error {
	// Navigate behind the native loading surface. Showing a new, empty
	// controller first would flash a white frame in dark mode.
	if err := w.controller.call(putVisible, 0); err != nil {
		return err
	}
	if err := w.controller.call(getView, uintptr(unsafe.Pointer(&w.view))); err != nil {
		return err
	}
	var settings *object
	if err := w.view.call(getSettings, uintptr(unsafe.Pointer(&settings))); err != nil {
		return err
	}
	defer settings.release()
	for _, setter := range []int{putWebMessages, putStatusBar, putDevTools, putHostObjects} {
		if err := settings.call(setter, 0); err != nil {
			return err
		}
	}
	start := combridge.New[navigationHandler](w)
	defer start.Close()
	load := combridge.New[loadedHandler](w)
	defer load.Close()
	popup := combridge.New[popupHandler](w)
	defer popup.Close()
	filter := combridge.New[resourceHandler](w)
	defer filter.Close()
	for _, event := range []struct {
		slot    int
		handler uintptr
	}{
		{addStarting, start.Ref()}, {addCompleted, load.Ref()}, {addNewWindow, popup.Ref()}, {addResourceRequested, filter.Ref()},
	} {
		var token int64
		if err := w.view.call(event.slot, event.handler, uintptr(unsafe.Pointer(&token))); err != nil {
			return err
		}
	}
	const document = 1 // COREWEBVIEW2_WEB_RESOURCE_CONTEXT_DOCUMENT
	if err := w.view.call(addResourceFilter, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("*"))), document); err != nil {
		return err
	}
	if err := w.resize(); err != nil {
		return err
	}
	uri, err := windows.UTF16PtrFromString(w.url)
	if err != nil {
		return err
	}
	return w.view.call(navigate, uintptr(unsafe.Pointer(uri)))
}

// The app can reload itself with a new import ID in the URL fragment.
// No other path, host, port, query, external protocol or popup is needed.
func (w *window) allows(uri string) bool {
	root, _, _ := strings.Cut(w.url, "#")
	target, _, _ := strings.Cut(uri, "#")
	return target == root
}

func (w *window) allowedRequest(args *object) bool {
	var uri *uint16
	err := args.call(getURI, uintptr(unsafe.Pointer(&uri)))
	if uri != nil {
		defer windows.CoTaskMemFree(unsafe.Pointer(uri))
	}
	return err == nil && uri != nil && w.allows(windows.UTF16PtrToString(uri))
}

func (w *window) starting(args *object) {
	if !w.allowedRequest(args) {
		args.call(putCancel, 1)
	}
}

// NavigationStarting alone cancels display, but the first HTTP request
// can already be in flight. Respond locally before it reaches the network.
func (w *window) document(args *object) {
	var req *object
	if err := args.call(getRequest, uintptr(unsafe.Pointer(&req))); err == nil && req != nil {
		defer req.release()
		if w.allowedRequest(req) {
			return
		}
	}
	args.call(putResponse, uintptr(unsafe.Pointer(w.denied)))
}

func (w *window) popup(args *object) { args.call(putHandled, 1) }

func (w *window) loaded(args *object) {
	if w.ready || w.closing || w.hwnd == 0 {
		return
	}
	var success int32
	if err := args.call(getSuccess, uintptr(unsafe.Pointer(&success))); err != nil || success == 0 {
		w.fail(errors.New("cannot open the local viewer"))
		return
	}
	if !w.minimized {
		if err := w.resize(); err != nil {
			w.fail(err)
			return
		}
		if err := w.controller.call(putVisible, 1); err != nil {
			w.fail(err)
			return
		}
	}
	user.NewProc("KillTimer").Call(w.hwnd, 1)
	w.ready = true
	if focused, _, _ := user.NewProc("GetFocus").Call(); focused == w.hwnd {
		w.controller.call(moveFocus, 0)
	}
}

// Closing a WebView controller bypasses the page's beforeunload check.
// Reuse the editor's existing draft guard before destroying the window.
func (w *window) checkDraft() error {
	const check = `window.dispatchEvent(new Event("beforeunload", {cancelable:true})) ||
		confirm(document.documentElement.lang.startsWith("zh") ? "放弃未保存的修改并退出？" : "Discard unsaved edits and quit?")`
	done := combridge.New[closeHandler](w)
	defer done.Close()
	return w.view.call(executeScript, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(check))), done.Ref())
}

func (w *window) checked(code uintptr, result *uint16) {
	if action := closeAction(code, result); action != 0 {
		post.Call(w.hwnd, action, 0, 0)
	} else {
		w.closing = false
	}
}

func closeAction(code uintptr, result *uint16) uintptr {
	if int32(code) == 0 && result != nil {
		switch windows.UTF16PtrToString(result) {
		case "true":
			return wmExit
		case "false":
			return 0
		}
	}
	return wmConfirmExit
}
