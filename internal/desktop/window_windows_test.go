//go:build amd64 || arm64

package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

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
	if os.Getenv("DIFFRAIL_DESKTOP_TEST") != "1" {
		t.Skip("set DIFFRAIL_DESKTOP_TEST=1 to exercise the native window")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	// WebView2 releases its private profile asynchronously on shutdown.
	t.Cleanup(func() { time.Sleep(1200 * time.Millisecond) })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var ready, escaped atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>Diffrail</title><script>
			window.addEventListener('load', () => {
				if (location.hash !== '#test') return;
				window.open('/popup');
				location.assign('/blocked');
				setTimeout(() => fetch('/ready'), 350);
			});
			</script>`))
		case "/popup", "/blocked":
			t.Logf("unexpected request %s: %s", r.URL.Path, r.Header.Get("Sec-Fetch-Dest"))
			escaped.Store(true)
		case "/ready":
			ready.Store(true)
			cancel()
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	if err := Run(ctx, s.URL+"/#test", "Window test"); err != nil {
		t.Fatal(err)
	}
	if !ready.Load() || escaped.Load() {
		t.Fatalf("ready=%v, opened a disallowed URL=%v", ready.Load(), escaped.Load())
	}
}
