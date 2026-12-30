package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRiskPagesAndSourceScope(t *testing.T) {
	repo := testRepo(t)
	const selected = "migration.sql"
	const last = "TRUNCATE TABLE audit_logs;"
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo.Dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(selected, strings.Repeat("DROP TABLE cache;\n", 12)+last+"\n")
	write("other.sql", "DROP TABLE other;\n")
	c := mockAI(t, repo, func(http.ResponseWriter, *http.Request) {
		t.Error("risk review contacted the model")
	})
	c.start["path"] = selected
	id := c.call(t, "start", c.start, 200).Session
	c.call(t, "risks", map[string]any{"session": id, "path": "other.sql"}, 400)
	c.call(t, "risks", map[string]any{"session": id, "page": -1}, 400)

	// Each session selects one small file, so the first scan finishes in one request.
	page := func(session string, index, pages, total, count int) []riskLink {
		t.Helper()
		body := fmt.Sprintf(`{"session":%q,"page":%d}`, session, index)
		w := c.send(t, c.request(t, "POST", "/api/ai/risks", body), 200)
		var p struct {
			Done                        bool
			Page, Pages, Total, Scanned int
			Items                       []riskLink
		}
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || !p.Done || p.Scanned != 1 ||
			p.Page != index || p.Pages != pages || p.Total != total || len(p.Items) != count {
			t.Fatalf("unexpected risk page: %s", w.Body)
		}
		if strings.Contains(w.Body.String(), "TABLE") || strings.Contains(w.Body.String(), c.key) {
			t.Fatal("risk links exposed source text or a credential")
		}
		return p.Items
	}
	first := page(id, 0, 2, 13, 12)
	tail := page(id, 1, 2, 13, 1)[0]
	if first[0].New != 1 || first[11].New != 12 || tail.New != 13 || tail.Kind != "destructive" ||
		tail.Path != selected || tail.ID == "" || page(id, 1, 2, 13, 1)[0].ID != tail.ID {
		t.Fatal("missing, unstable or misplaced risk link")
	}
	c.call(t, "risks", map[string]any{"session": id, "page": 2}, 400)
	node := map[string]any{"session": id, "node": tail.ID}
	source := c.call(t, "source", node, 200)
	if source.Path != selected || len(source.Lines) != 1 || source.Lines[0].New != 13 || source.Lines[0].Text != last {
		t.Fatal("risk handle must open only the marked statement")
	}
	c.call(t, "summarize", node, 404)
	c.call(t, "ask", map[string]any{"session": id, "node": tail.ID, "question": "Why?"}, 404)

	c.start["path"], c.start["full"] = "other.sql", true
	other := c.call(t, "start", c.start, 200).Session
	c.call(t, "source", map[string]any{"session": other, "node": tail.ID}, 404)
	c.call(t, "risks", map[string]any{"session": other}, 422)
	c.plan(t, other)
	write(selected, "SELECT 1;\n")
	c.send(t, c.request(t, "GET", "/api/files?mode=all&force=1", ""), 200)
	c.call(t, "risks", map[string]any{"session": id}, 409)
	c.call(t, "source", node, 409)
	if page(other, 0, 1, 1, 1)[0].Path != "other.sql" {
		t.Fatal("unrelated edit affected a single-file plan")
	}
	for _, session := range []string{id, other} {
		c.call(t, "forget", map[string]any{"session": session}, 204)
		c.call(t, "risks", map[string]any{"session": session}, 410)
	}
	c.call(t, "source", node, 410)
}
