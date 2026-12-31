package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDesktopCloseWhileOpening(t *testing.T) {
	start := &initialSource{ready: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := start.wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("closing with a pending source: %v", err)
	}
	start.err = errors.New("unreadable source")
	close(start.ready)
	if err := start.wait(ctx); err != start.err {
		t.Fatalf("lost source error during shutdown: %v", err)
	}
}

func TestDesktopStartupGate(t *testing.T) {
	start := &initialSource{ready: make(chan struct{})}
	const token = "test-local"
	client := testClient{localHandler(testHost, token, start), token}
	// The shell can load and invalid requests are blocked even before
	// a slow project or PDF has opened.
	page := client.send(t, client.request(t, "GET", "/", ""), 200)
	if !strings.Contains(page.Body.String(), "app.mjs") {
		t.Fatal("missing viewer")
	}
	list := client.request(t, "GET", "/api/files?mode=all", "")
	list.Header.Del("Authorization")
	client.send(t, list, http.StatusUnauthorized)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	aborted := client.request(t, "GET", "/api/files?mode=all", "").WithContext(ctx)
	client.handler.ServeHTTP(httptest.NewRecorder(), aborted)
	start.api = newSources(newApp(testRepo(t), false))
	close(start.ready)
	client.list(t, "all", false)
}
