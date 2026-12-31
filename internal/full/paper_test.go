package full

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/provider"
)

func replyPaper(t *testing.T, w http.ResponseWriter, groups, topics []provider.Group) bool {
	t.Helper()
	content := map[string]any{"groups": groups}
	if len(topics) > 0 {
		content["topics"] = topics
	}
	b, err := json.Marshal(content)
	if err != nil {
		t.Error(err)
	}
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":9}}`, string(b))
	return true
}

func TestShortPaperSharesEvidenceAndRebindsLinks(t *testing.T) {
	client := fullClient(t, func(w http.ResponseWriter, _ *http.Request, items []provider.Item, system string) bool {
		if !strings.HasPrefix(system, "TREE.") || len(items) != 3 {
			t.Errorf("short paper did not use TREE: %q", system)
		}
		fact := provider.Link{Role: "evidence", ID: 3, Note: "Table 2: 95%"}
		a := provider.Link{Role: "claim", ID: 1, Note: "Reduces cost"}
		return replyPaper(t, w, []provider.Group{
			{Title: "Table", Impact: "Result", IDs: []int{3}, Links: []provider.Link{fact}},
			{Title: "Abstract", Impact: "Background", IDs: []int{1}, Links: []provider.Link{a}},
			{Title: "Method", Impact: "Design", IDs: []int{2}},
		}, []provider.Group{
			{Title: "Lower cost", Impact: "Cost fell", IDs: []int{1}, Links: []provider.Link{fact}},
			{Title: "Accuracy", Impact: "Stable", IDs: []int{3, 2}, Links: []provider.Link{fact}},
		})
	})
	client.SetSource("paper")
	keys := []string{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("b", 64)}
	m := &Memo{}
	for pass := range 2 {
		j := New(client, "en", 0, m)
		fresh := planKeys(t, j, keys, 100*pass)
		p, err := j.Step(t.Context(), 0, j.Estimate)
		if err != nil || p.Phase != "done" || p.Calls != 1-pass || p.Covered != 3 {
			t.Fatalf("unexpected paper tree: %+v %v", p, err)
		}
		roots := j.Roots()
		verifyTree(t, roots, fresh)
		if len(roots) != 2 || roots[0].Title != "Lower cost" || len(roots[0].PaperLinks()) != 2 {
			t.Fatalf("singleton claim or its links lost: %+v", roots[0])
		}
		for _, n := range roots {
			links := n.PaperLinks()
			if len(links) == 0 || links[0].Role != "evidence" || links[0].Note != "Table 2: 95%" ||
				n.links[0].leaf != fresh[2] || links[0].Scope.Files[0].Revision != fmt.Sprint(100*pass) {
				t.Fatalf("cross-topic link lost or rebound to the wrong occurrence: %+v", links)
			}
		}
		data, err := m.Snapshot("")
		if err != nil || strings.Contains(string(data), "same.go") || strings.Contains(string(data), "source text") {
			t.Fatalf("archive contains source text or invalid data: %v", err)
		}
		m = &Memo{}
		if err := m.Restore("", data); err != nil {
			t.Fatal(err)
		}
	}
	// A removed source must never silently point at a different excerpt.
	j := New(client, "en", 0, m)
	planKeys(t, j, keys[:2], 300)
	if got := j.Roots()[0].PaperLinks(); len(got) != 1 || got[0].Role != "claim" {
		t.Fatalf("stale evidence after removal: %+v", got)
	}
}

func TestSplitShortPaperMergesOnlyOnce(t *testing.T) {
	client := fullClient(t, func(w http.ResponseWriter, _ *http.Request, items []provider.Item, system string) bool {
		if strings.HasPrefix(system, "BLOCKS.") {
			return false
		}
		if !strings.HasPrefix(system, "MERGE.") || len(items) != 4 {
			t.Error("expected one summaries-only merge")
		}
		for _, item := range items {
			if item.Evidence != "Effect" {
				t.Error("merge included raw evidence")
			}
		}
		groups := interleave(4, 4)
		groups[0].Links = []provider.Link{{Role: "evidence", ID: 4, Note: "Fig. 1"}}
		return replyPaper(t, w, groups, nil)
	})
	client.SetSource("paper")
	j := New(client, "en", 0, &Memo{})
	for i := range 4 {
		addBlock(t, j, fmt.Sprint(i), strings.Repeat("x", 7600))
	}
	j.Total = 4
	last := j.level[3]
	plan, err := j.Plan(t.Context(), nil, "all", nil)
	if err != nil || plan.Strategy != "batch" || len(j.queue) != 2 || plan.Estimate <= j.estimate {
		t.Fatalf("missing merge in plan: %+v %v", plan, err)
	}
	p, err := j.Step(t.Context(), 0, 0)
	if err != nil || p.Phase != "merge" || p.Calls != 2 {
		t.Fatalf("expected merge after two blocks requests: %+v %v", p, err)
	}
	p, err = j.Step(t.Context(), p.Cursor, 0)
	if err != nil || p.Phase != "done" || p.Calls != 3 || len(j.Roots()[0].links) != 1 || j.Roots()[0].links[0].leaf != last {
		t.Fatalf("split paper lost forward link: %+v %v", p, err)
	}
}

func TestPaperMergeUsesRoleMatchedLeaf(t *testing.T) {
	// The first round yields four topics for 13 inputs and five for 17.
	// Both need a global merge to link evidence across the two batches.
	for _, count := range []int{13, 17} {
		t.Run(fmt.Sprint(count), func(t *testing.T) { mergePaper(t, count) })
	}
}

func mergePaper(t *testing.T, count int) {
	const result = "Table 4: 8.2% gain"
	client := fullClient(t, func(w http.ResponseWriter, _ *http.Request, items []provider.Item, system string) bool {
		leaf := strings.HasPrefix(system, "BLOCKS.")
		n := len(items)
		groups := interleave(n, max(2, (n+3)/4))
		if leaf {
			groups = interleave(n, n)
		}
		var evidence int
		for _, item := range items {
			if !leaf && strings.Contains(item.Evidence, "source text") {
				t.Error("merge resent paper text")
			}
			if leaf && item.Label == fmt.Sprint(count-1) || !leaf && strings.Contains(item.Evidence, result) {
				evidence = item.ID
			}
		}
		if evidence != 0 {
			for i := range groups {
				if leaf && groups[i].IDs[0] != evidence {
					continue
				}
				groups[i].Links = []provider.Link{{Role: "evidence", ID: evidence, Note: result}}
			}
		}
		return replyPaper(t, w, groups, nil)
	})
	client.SetSource("paper")
	j := New(client, "en", 0, &Memo{})
	fresh := planKeys(t, j, keysForReview(count), 10)
	for j.Phase != "done" {
		p, err := j.Step(t.Context(), j.Cursor, 0)
		if err != nil || p.Phase == "error" || p.Calls > 5 {
			t.Fatalf("merge failed: %+v %v", p, err)
		}
	}
	verifyTree(t, j.Roots(), fresh)
	if j.Calls != 5 {
		t.Fatalf("unexpected requests: %+v", j.Progress)
	}
	for _, root := range j.Roots() {
		if len(root.links) != 1 || root.links[0].leaf != fresh[count-1] {
			t.Fatalf("recursive link did not reach the experiment: %+v", root.links)
		}
	}
}

func TestPaperFigureSignalsAcrossBatchesAndOverview(t *testing.T) {
	client := reuseClient(t)
	client.SetSource("paper")
	j := New(client, "en", 0, &Memo{})
	keys := keysForReview(13)
	keys[0], keys[12] = "See Fig. 3", "Figure 3: plot"
	fresh := planKeys(t, j, keys, 0)
	evidence, err := j.Evidence()
	if err != nil || len(evidence) != 13 || !strings.HasSuffix(DirectItems(evidence)[0].Label, "[figure #13]") {
		t.Fatalf("missing overview figure signal: %v", err)
	}
	if j.level[0] != fresh[0] || j.level[1] != fresh[12] {
		t.Fatal("figure was not moved into the same merge as its citation")
	}
}

func TestPaperMergeKeepsTheChosenExperimentAndNoteTogether(t *testing.T) {
	a, b := &Node{}, &Node{}
	a.links = []paperRef{{"evidence", "Table 1: +2%", a}}
	b.links = []paperRef{{"evidence", "Table 2: +30%", b}}
	child := branch("Results", "Two experiments", []*Node{a, b})
	parent := &Node{}
	linkTopics([]*Node{parent}, []provider.Group{{Links: []provider.Link{
		{Role: "evidence", ID: 1, Note: "Table 2: +30%"},
		{Role: "limit", ID: 1, Note: "Missing role"},
	}}}, []*Node{child})
	if len(parent.links) != 1 || parent.links[0] != a.links[0] {
		t.Fatalf("invented or mismatched evidence: %+v", parent.links)
	}
}

func TestRejectInvalidPaperArchives(t *testing.T) {
	header := "1\n" + strings.Repeat("a", 64) + "\tTitle\tImpact\t"
	link := `{"role":"evidence","id":1,"note":"Result"}`
	for _, bad := range []string{
		strings.Replace(link, "1", "2", 1),
		strings.Replace(link, "evidence", "other", 1),
		strings.Replace(link, "Result", strings.Repeat("A", 97), 1),
		strings.Repeat(link+",", provider.MaxLinks) + link,
	} {
		if err := (&Memo{}).Restore("", []byte(header+"["+bad+"]\n")); err == nil {
			t.Errorf("accepted invalid link: %s", bad)
		}
	}
}
