package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lvdousha26/diffrail/internal/intake"
)

const study = "Abstract\nSee Figure 1 for retrieval speed.\nMethods\nWe vary the index.\nResults\nFigure 1. Mean time over five runs.\n\nLimitations\nOne machine.\n"

func newPaperAI(t *testing.T, handler http.HandlerFunc) testAI {
	t.Helper()
	const name = "study.txt"
	r, err := intake.Open(t.Context(), intake.Input{Name: name, Files: []intake.Entry{{Path: name, Data: []byte(study)}}})
	if err != nil {
		t.Fatal(err)
	}
	c := mockAI(t, r, handler)
	c.start["paper"] = true
	return c
}

func TestPaperCitationsAndModeIsolation(t *testing.T) {
	var calls atomic.Int32
	c := newPaperAI(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
			t.Error("missing paper input")
			return
		}
		if calls.Add(1) == 1 {
			if !strings.Contains(req.Messages[0].Content, "links") || !strings.Contains(req.Messages[1].Content, "figure #") {
				t.Error("missing paper relationship hint")
			}
			writeGroups(w, `{"title":"Time","impact":"See trial","ids":[1,2],"links":[{"role":"evidence","id":3,"note":"Five runs."},{"role":"limit","id":9,"note":"Unknown."}]},{"title":"Conditions","impact":"Small study","ids":[3,4],"links":[{"role":"evidence","id":3,"note":"Five runs."}]}`)
			return
		}
		if strings.Contains(req.Messages[0].Content, "links") {
			t.Error("stale paper prompt")
		}
		writeGroups(w, `{"title":"Reading","impact":"Document","ids":[1]}`)
	})
	id := c.call(t, "start", c.start, 200).Session
	root := map[string]any{"session": id, "node": "root"}
	reply := c.call(t, "summarize", root, 200)
	if len(reply.Groups) != 2 {
		t.Fatal("expected two paper claims")
	}
	for _, group := range reply.Groups {
		if group.Paper == nil || len(group.Paper.Links) < 2 {
			t.Fatalf("missing evidence or local figure %+v", group)
		}
		ref, fig := group.Paper.Links[0], group.Paper.Links[1]
		if ref.Role != "evidence" || ref.Page != 0 || ref.Line != 5 || ref.End != 6 || ref.Section != "Results" ||
			!fig.Local || fig.Line != 6 || !strings.HasPrefix(fig.Note, "Figure 1.") {
			t.Fatalf("unexpected source mapping: %+v", group.Paper)
		}
	}
	if !c.call(t, "summarize", root, 200).Cached || calls.Load() != 1 {
		t.Error("backtracking spent tokens")
	}
	q := map[string]any{"session": id, "mode": "all", "tag": c.start["tag"], "lang": "zh"}
	root["session"] = c.call(t, "start", q, 200).Session
	if topics := c.call(t, "summarize", root, 200).Groups; len(topics) != 1 || topics[0].Paper != nil || calls.Load() != 2 {
		t.Fatal("paper and ordinary reading shared cached results")
	}
}

func TestPaperSmartCitationRetry(t *testing.T) {
	var calls atomic.Int32
	c := newPaperAI(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			writeGroups(w, `{"title":"Results","impact":"Faster","ids":[2,3],"links":[{"role":"evidence","id":3,"note":"Five trials."}]},{"title":"Broken","impact":"Missing","ids":[]}`)
			return
		}
		writeGroups(w, `{"title":"Speed","impact":"Timing","ids":[1,2],"links":[{"role":"evidence","id":1,"note":"Different fact."},{"role":"method","id":1,"note":"No pointer."}]},{"title":"Scope","impact":"Conditions","ids":[3],"links":[{"role":"limit","id":3,"note":"One machine."}]}`)
	})
	c.start["smart"], c.start["full"], c.start["contextTokens"] = true, true, 65536
	id := c.call(t, "start", c.start, 200).Session
	if p := c.plan(t, id); p.Total != 4 || p.Strategy != "direct" {
		t.Fatalf("unexpected plan: %+v", p)
	}
	if p := c.step(t, id, 0, 0); p.Phase != "error" || p.Reused != 2 {
		t.Fatalf("failed to reuse: %+v", p)
	}
	p := c.step(t, id, 1, 0)
	if p.Phase != "done" || len(p.Groups) != 2 {
		t.Fatalf("retry failed: %+v", p)
	}
	first, second := p.Groups[0].Paper.Links, p.Groups[1].Paper.Links
	if len(first) < 2 || first[0].Line != 5 || first[0].Note != "Five trials." || !first[1].Local || len(second) == 0 || second[0].Line != 8 {
		t.Fatalf("bad retry citations: %+v %+v", first, second)
	}
}

func TestPaperRejectsGit(t *testing.T) {
	c := mockAI(t, testRepo(t), func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	c.start["paper"] = true
	c.call(t, "start", c.start, 400)
}
