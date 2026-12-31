package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lvdousha26/diffrail/internal/profile"
)

func isolateProfile(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	if profile.Supported {
		if path, err := os.UserCacheDir(); err != nil || path != base {
			t.Fatal("profile directory not isolated")
		}
	}
	return filepath.Join(base, "Diffrail", "model.dpapi")
}

func (c testAI) settings(t *testing.T, request map[string]any, want int) map[string]any {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	w := c.send(t, c.request(t, "POST", "/api/ai/profile", string(body)), want)
	if strings.Contains(w.Body.String(), c.key) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("profile response disclosed a key or was cacheable")
	}
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	for k := range result {
		switch k {
		case "supported", "savedId", "baseUrl", "model", "hasKey", "autoOpen", "error":
		default:
			t.Fatal("unexpected profile response field")
		}
	}
	return result
}

func TestModelProfile(t *testing.T) {
	path := isolateProfile(t)
	var calls atomic.Int32
	c := mockAI(t, testRepo(t), func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeGroups(w, `{"title":"Changed","impact":"Updated text.","ids":[1]}`)
	})
	read := map[string]any{"action": "read"}
	if c.settings(t, read, 200)["supported"] != profile.Supported {
		t.Fatal("wrong platform capability")
	}
	req := c.request(t, "POST", "/api/ai/profile", `{"action":"read"}`)
	req.Header.Del("Authorization")
	c.send(t, req, 401)
	c.settings(t, map[string]any{"action": "read", "key": c.key}, 400)
	c.settings(t, map[string]any{"action": "unknown"}, 400)
	save := map[string]any{"action": "save", "baseUrl": c.start["baseUrl"], "model": "test", "key": c.key}
	if !profile.Supported {
		c.settings(t, save, 503)
		return
	}
	// A one-time review and its expiry must never create a saved profile.
	once := c.call(t, "start", c.start, 200)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("implicit save")
	}
	saved := c.settings(t, save, 200)
	id, _ := saved["savedId"].(string)
	if id == "" || saved["hasKey"] != true || saved["model"] != "test" ||
		saved["baseUrl"] != c.start["baseUrl"] || !maps.Equal(saved, c.settings(t, read, 200)) {
		t.Fatal("settings not restored")
	}
	start := maps.Clone(c.start)
	start["savedId"], start["key"] = id, ""
	first := c.call(t, "start", start, 200)
	for _, url := range []string{"https://example.invalid/v1", c.start["baseUrl"].(string) + "/other"} {
		changed := maps.Clone(start)
		changed["baseUrl"] = url
		c.call(t, "start", changed, 422)
		c.settings(t, map[string]any{"action": "save", "expectedId": id, "savedId": id, "baseUrl": url, "model": "test"}, 422)
	}
	mixed := maps.Clone(start)
	mixed["key"] = c.key
	c.call(t, "start", mixed, 400)
	mixed = map[string]any{"mode": "all", "tag": c.start["tag"], "lang": "zh", "session": first.Session, "savedId": id}
	c.call(t, "start", mixed, 400)
	delete(mixed, "savedId")
	next := c.call(t, "start", mixed, 200)
	if calls.Load() != 0 {
		t.Fatal("profile management contacted the provider")
	}
	c.call(t, "summarize", map[string]any{"session": next.Session, "node": "root"}, 200)
	c.settings(t, save, 422) // stale window with no previous ID
	save["key"], save["expectedId"], save["savedId"], save["model"] = "", id, id, "changed"
	updated := c.settings(t, save, 200)
	newID, _ := updated["savedId"].(string)
	if newID == id || newID == "" || updated["hasKey"] != true {
		t.Fatal("switching the model lost the key or reused a stale ID")
	}
	c.call(t, "start", start, 422)
	c.call(t, "summarize", map[string]any{"session": next.Session, "node": "root"}, 410)
	c.settings(t, map[string]any{"action": "delete", "expectedId": id}, 422)
	start["savedId"], start["model"] = newID, "changed"
	s := c.call(t, "start", start, 200)
	c.call(t, "summarize", map[string]any{"session": s.Session, "node": "root"}, 200)
	c.settings(t, map[string]any{"action": "delete", "expectedId": newID}, 200)
	c.call(t, "start", start, 422)
	c.call(t, "summarize", map[string]any{"session": s.Session, "node": "root"}, 410)
	c.call(t, "summarize", map[string]any{"session": once.Session, "node": "root"}, 200)
	if _, err := os.Stat(path); !os.IsNotExist(err) || calls.Load() != 3 {
		t.Fatal("delete failed or one-time session affected")
	}
}

func TestProfileFailures(t *testing.T) {
	if !profile.Supported {
		t.Skip("local persistence unavailable")
	}
	path := isolateProfile(t)
	c := mockAI(t, testRepo(t), func(http.ResponseWriter, *http.Request) { t.Error("unexpected model call") })
	save := map[string]any{"action": "save", "baseUrl": "https://example.invalid", "model": "test"}
	c.settings(t, save, 400) // no implicit key for remote endpoints
	save["baseUrl"], save["key"] = "http://example.invalid", c.key
	c.settings(t, save, 400)
	save["baseUrl"], save["model"] = c.start["baseUrl"], c.key
	c.settings(t, save, 400)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	c.settings(t, map[string]any{"action": "read"}, 503)
	save["model"] = "test"
	c.settings(t, save, 503)
	c.call(t, "start", c.start, 200) // manual still available
	c.settings(t, map[string]any{"action": "delete", "expectedId": ""}, 200)
	save["key"] = ""
	if c.settings(t, save, 200)["hasKey"] != false {
		t.Fatal("anonymous loopback profile gained a key")
	}
}

func TestProfileStartup(t *testing.T) {
	path := isolateProfile(t)
	c := mockAI(t, testRepo(t), func(http.ResponseWriter, *http.Request) {
		t.Error("profile management contacted the provider")
	})
	read := map[string]any{"action": "read"}
	if startupEnabled() || startupAllowed("") || c.settings(t, read, 200)["autoOpen"] != false {
		t.Fatal("startup enabled on a fresh installation")
	}
	for _, bad := range []map[string]any{
		{"action": "startup", "autoOpen": true},
		{"action": "startup", "expectedId": "id"},
		{"action": "startup", "expectedId": "id", "autoOpen": nil},
		{"action": "startup", "expectedId": "id", "autoOpen": true, "key": c.key},
		{"action": "read", "autoOpen": false},
		{"action": "delete", "autoOpen": true},
	} {
		c.settings(t, bad, 400)
	}
	toggle := map[string]any{"action": "startup", "expectedId": "stale", "autoOpen": true}
	if !profile.Supported {
		c.settings(t, toggle, 503)
		return
	}
	save := map[string]any{"action": "save", "baseUrl": c.start["baseUrl"], "model": "test", "key": c.key}
	saved := c.settings(t, save, 200)
	id := saved["savedId"].(string)
	fields := modelSettings{BaseURL: saved["baseUrl"].(string), Model: "test", SavedID: id}
	if saved["autoOpen"] != false || fields.restoreStartup() != errProfileChanged || fields.Key != "" {
		t.Fatal("saving settings implicitly granted startup access")
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	start := maps.Clone(c.start)
	start["savedId"], start["key"] = id, ""
	first := c.call(t, "start", start, 200)
	c.settings(t, toggle, 422)
	toggle["expectedId"] = id
	enabled := c.settings(t, toggle, 200)
	if enabled["savedId"] != id || enabled["autoOpen"] != true || !maps.Equal(enabled, c.settings(t, read, 200)) ||
		!startupEnabled() || !startupAllowed(id) || startupAllowed("different") {
		t.Fatal("startup not bound to the saved settings")
	}
	allowed := fields
	if err := allowed.restoreStartup(); err != nil || allowed.Key != c.key {
		t.Fatal("could not restore the authorized configuration")
	}
	for _, change := range []func(*modelSettings){
		func(m *modelSettings) { m.Model += "-other" },
		func(m *modelSettings) { m.BaseURL += "/other" },
		func(m *modelSettings) { m.SavedID = "different" },
		func(m *modelSettings) { m.SavedID = "" },
	} {
		m := fields
		change(&m)
		if m.restoreStartup() != errProfileChanged || m.Key != "" {
			t.Fatal("automatic startup accepted a different provider identity")
		}
	}
	toggle["autoOpen"] = false
	if !maps.Equal(saved, c.settings(t, toggle, 200)) || startupEnabled() || startupAllowed(id) || fields.restoreStartup() != errProfileChanged {
		t.Fatal("startup access not revoked")
	}
	if current, err := os.ReadFile(path); err != nil || !bytes.Equal(current, original) {
		t.Fatal("changing startup preference rewrote credentials")
	}
	// A session already open remains valid after both toggles.
	c.call(t, "start", map[string]any{"mode": "all", "tag": c.start["tag"], "lang": "zh", "session": first.Session}, 200)
	toggle["autoOpen"] = true
	c.settings(t, toggle, 200)
	save["model"], save["expectedId"] = "replacement", id
	replaced := c.settings(t, save, 200)
	if replaced["autoOpen"] != false || startupEnabled() || startupAllowed(id) {
		t.Fatal("replacing credentials inherited a previous grant")
	}
	c.settings(t, toggle, 422)
	save["expectedId"], save["autoOpen"] = replaced["savedId"], true
	withGrant := c.settings(t, save, 200)
	newID := withGrant["savedId"].(string)
	if withGrant["autoOpen"] != true || !startupAllowed(newID) {
		t.Fatal("explicit opt-in during save not honored")
	}
	c.settings(t, map[string]any{"action": "delete", "expectedId": newID}, 200)
	if startupEnabled() || startupAllowed(newID) {
		t.Fatal("deleting profile retained authorization")
	}
}

func TestProfileStartupConcurrentReplacement(t *testing.T) {
	if !profile.Supported {
		t.Skip("local persistence unavailable")
	}
	isolateProfile(t)
	enable, disable := true, false
	save := profileRequest{Action: "save", modelSettings: modelSettings{BaseURL: "http://localhost:12345", Model: "local"}}
	first, err := save.apply()
	if err != nil {
		t.Fatal(err)
	}
	old := profileRequest{Action: "startup", ExpectedID: first.ID, AutoOpen: &disable}
	save.ExpectedID, save.AutoOpen = first.ID, &enable
	done := make(chan error, 1)
	go func() {
		_, err := old.apply()
		done <- err
	}()
	next, saveErr := save.apply()
	if err := <-done; err != nil && err != errProfileChanged {
		t.Fatal(err)
	}
	if saveErr != nil || !startupAllowed(next.ID) || startupAllowed(first.ID) {
		t.Fatal("stale toggle interfered with a replacement profile")
	}
}
