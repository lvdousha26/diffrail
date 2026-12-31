//go:build amd64 || arm64

package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestDraftGuard(t *testing.T) {
	for _, tc := range []struct {
		code   uintptr
		result *uint16
		want   uintptr
	}{
		{0, windows.StringToUTF16Ptr("true"), wmExit},
		{0, windows.StringToUTF16Ptr("false"), 0},
		{0, nil, wmConfirmExit},
		{0, windows.StringToUTF16Ptr("null"), wmConfirmExit},
		{0, windows.StringToUTF16Ptr("unexpected"), wmConfirmExit},
		{uintptr(windows.E_FAIL), windows.StringToUTF16Ptr("true"), wmConfirmExit},
	} {
		if got := closeAction(tc.code, tc.result); got != tc.want {
			t.Errorf("close check (%#x, %p) = %d, want %d", tc.code, tc.result, got, tc.want)
		}
	}
}

func TestNavigationScope(t *testing.T) {
	const root = "http://127.0.0.1:52010/"
	w := &window{url: root + "#session"}
	for _, uri := range []string{root, w.url, root + "#session.source"} {
		if !w.allows(uri) {
			t.Errorf("blocked viewer reload %q", uri)
		}
	}
	for _, uri := range []string{
		"http://127.0.0.1:52011/", "http://127.0.0.1:52010@example.org/",
		"http://localhost:52010/", root + "api/files", root + "?x=1",
		"file:///C:/", "about:blank", "javascript:void(0)", "https://example.org/",
	} {
		if w.allows(uri) {
			t.Errorf("allowed foreign navigation %q", uri)
		}
	}
}

// Run only on an interactive Windows desktop with WebView2 installed.
// The fixture never opens an external address or uses a real access token.
func TestStandalone(t *testing.T) {
	mode := os.Getenv("DIFFRAIL_DESKTOP_TEST")
	if mode != "1" && mode != "close" && mode != "failure" {
		t.Skip("set DIFFRAIL_DESKTOP_TEST to 1, close or failure to exercise the native window")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	// WebView2 releases its private profile asynchronously on shutdown.
	t.Cleanup(func() { time.Sleep(1200 * time.Millisecond) })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	title := "Window test " + strconv.Itoa(os.Getpid())
	caption := windows.StringToUTF16Ptr("Diffrail — " + title)
	find := user.NewProc("FindWindowW")
	isVisible := user.NewProc("IsWindowVisible")
	visible := func() uintptr {
		hwnd, _, _ := find.Call(0, uintptr(unsafe.Pointer(caption)))
		shown, _, _ := isVisible.Call(hwnd)
		if shown == 0 {
			return 0
		}
		return hwnd
	}
	start := time.Now()
	var ready, escaped, opened atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			t.Logf("first navigation after %v", time.Since(start))
			if hwnd := visible(); hwnd != 0 {
				opened.Store(true)
				for _, size := range []uintptr{0, 1} { // ICON_SMALL, ICON_BIG
					if icon, _, _ := user.NewProc("SendMessageW").Call(hwnd, 0x007f, size, 0); icon == 0 {
						t.Errorf("WM_GETICON returned no icon for size %d", size)
					}
				}
			}
			if mode == "failure" {
				panic(http.ErrAbortHandler)
			}
			if mode == "close" {
				// Simulate a user closing the window during navigation.
				cancel()
				select {
				case <-r.Context().Done():
				case <-time.After(4 * time.Second):
					t.Error("viewer did not release the initial request on close")
				}
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>Diffrail</title><script>
			window.addEventListener('load', () => {
				if (location.hash !== '#test') return;
				window.open('/popup');
				location.assign('/blocked');
				setTimeout(() => fetch('/ready?hidden=' + document.hidden), 350);
			});
			</script>`))
		case "/popup", "/blocked":
			t.Logf("unexpected request %s: %s", r.URL.Path, r.Header.Get("Sec-Fetch-Dest"))
			escaped.Store(true)
		case "/ready":
			if r.URL.Query().Get("hidden") != "false" {
				t.Error("WebView never became visible")
			}
			ready.Store(true)
			cancel()
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for visible() == 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		t.Logf("native window visible after %v", time.Since(start))
	}()
	err := Run(ctx, s.URL+"/#test", title)
	cancel()
	<-done
	if (err != nil) != (mode == "failure") {
		t.Fatalf("unexpected result for %s: %v", mode, err)
	}
	if !opened.Load() || visible() != 0 {
		t.Fatalf("visible before serving the first page=%v, visible after close=%v", opened.Load(), visible() != 0)
	}
	if ready.Load() != (mode == "1") || escaped.Load() {
		t.Fatalf("ready=%v, opened a disallowed URL=%v", ready.Load(), escaped.Load())
	}
}
