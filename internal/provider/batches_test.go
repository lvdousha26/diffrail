package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func batchItems(n int) []Item {
	items := make([]Item, n)
	for i := range items {
		items[i] = Item{ID: i + 1, Label: fmt.Sprintf("path/%d.go", i), Evidence: "+if n <= 0 && b > 1 { return }"}
	}
	return items
}

func testGroups(parts ...[]int) []Group {
	groups := make([]Group, len(parts))
	for i, ids := range parts {
		groups[i] = Group{Title: fmt.Sprintf("Change %d", ids[0]), Impact: "Requests end sooner.", IDs: ids}
	}
	return groups
}

func groupReply(t *testing.T, parts ...[]int) string {
	t.Helper()
	return modelReply(t, map[string][]Group{"groups": testGroups(parts...)})
}

func modelReply(t *testing.T, answer map[string][]Group) string {
	t.Helper()
	content, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	return envelope(string(content), "stop")
}

func TestTreeRequest(t *testing.T) {
	leaves := testGroups([]int{5}, []int{3}, []int{1}, []int{4}, []int{2})
	parents := testGroups([]int{4, 1, 5}, []int{2, 3})
	parents[0].Title = "  Shared behavior  "
	response := modelReply(t, map[string][]Group{"groups": leaves, "topics": parents})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Messages []struct{ Content string }
			Max      int `json:"max_tokens"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 2 || body.Max < 2048 {
			t.Error("missing tree messages or insufficient response limit")
			return
		}
		if !strings.HasPrefix(body.Messages[0].Content, "TREE.") || !strings.Contains(body.Messages[1].Content, "path/4.go") {
			t.Error("missing tree instructions or evidence")
		}
		fmt.Fprint(w, response)
	}))
	defer server.Close()
	c := mustClient(t, server.URL, "")
	items := batchItems(5)
	if total, err := c.EstimateTree("en", items); err != nil || total <= 0 || calls.Load() != 0 {
		t.Fatalf("expected a local estimate, got %d, %v", total, err)
	}
	got, err := c.SummarizeTree(t.Context(), "en", items)
	parents[0].Title = strings.TrimSpace(parents[0].Title)
	if err != nil || calls.Load() != 1 || got.Usage == nil || got.Usage.Total != 113 ||
		!reflect.DeepEqual(got.Topics, parents) || len(got.Groups) != len(items) {
		t.Fatalf("unexpected tree or usage: %+v, %v", got, err)
	}
	for i, g := range got.Groups {
		if g.IDs[0] != i+1 || g.Title != fmt.Sprintf("Change %d", i+1) {
			t.Fatalf("wrong leaf order at %d: %+v", i, g)
		}
	}
	if !ValidTree(got.Topics, got.Groups, len(items)) || ValidTree(got.Topics, leaves, len(items)) {
		t.Fatal("cached leaves must follow item order")
	}
}

func TestSmallTree(t *testing.T) {
	c := mustClient(t, "http://127.0.0.1", "")
	leaves := testGroups([]int{1}, []int{2}, []int{3}, []int{4})
	for n := 2; n <= 4; n++ {
		items := batchItems(n)
		for _, lang := range []string{"en", "zh"} {
			if tokens, err := c.EstimateTree(lang, items); err != nil || tokens == 0 {
				t.Fatalf("estimating %d items: %d %v", n, tokens, err)
			}
			prompt, err := c.prepare(tree, lang, items)
			if err != nil || !strings.Contains(prompt.system, fmt.Sprintf("2–%d", n)) {
				t.Fatalf("wrong bounds for %d items: %v", n, err)
			}
			if n == 2 && strings.Contains(prompt.system, "[1,2]") {
				t.Fatal("example combines both IDs despite requiring two topics")
			}
		}
		parents := testGroups([]int{1}, []int{2, 3, 4}[:n-1])
		reply := modelReply(t, map[string][]Group{"groups": leaves[:n], "topics": parents})
		result, err := tree.decodeResponse([]byte(reply), n)
		if err != nil || !ValidTree(result.Topics, result.Groups, n) {
			t.Fatalf("valid %d-item tree: %v", n, err)
		}
		if ValidTree(parents[:1], leaves[:n], n) || ValidTree(parents, leaves[:n-1], n) {
			t.Fatal("incomplete cached tree accepted")
		}
		parents[1].IDs[0] = 1
		if ValidTree(parents, leaves[:n], n) {
			t.Fatal("duplicate cached parent ID accepted")
		}
	}
	leaves[0].Links = []Link{{ID: 2, Role: "claim", Note: "Wrong owner"}}
	if ValidTree(testGroups([]int{1}, []int{2}), leaves[:2], 2) {
		t.Fatal("cached leaf must cite itself")
	}
}

func TestBlockAndMergeRequests(t *testing.T) {
	items := batchItems(5)
	leaf := groupReply(t, []int{5}, []int{3}, []int{1}, []int{4}, []int{2})
	parent := groupReply(t, []int{4, 1, 5}, []int{2, 3})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
			t.Error("expected two messages")
			return
		}
		system, user := body.Messages[0].Content, body.Messages[1].Content
		var input struct{ Items []Item }
		if json.Unmarshal([]byte(user), &input) != nil || len(input.Items) != len(items) {
			t.Error("bad input data")
			return
		}
		switch call {
		case 1:
			if !strings.HasPrefix(system, "BLOCKS") || !strings.Contains(system, "简体中文") || !reflect.DeepEqual(input.Items, items) || !strings.Contains(user, "<= 0 && b >") {
				t.Error("wrong block prompt or escaped evidence")
			}
			fmt.Fprint(w, leaf)
		case 2:
			if !strings.HasPrefix(system, "MERGE") || !strings.Contains(system, "English") || strings.Contains(user, items[0].Evidence) || !strings.Contains(user, "Requests end sooner.") {
				t.Error("merge must only receive summaries")
			}
			fmt.Fprint(w, parent)
		default:
			t.Error("unexpected extra request")
		}
	}))
	defer server.Close()
	c := mustClient(t, server.URL, "")
	if _, err := c.Estimate("zh", items, false); err != nil || calls.Load() != 0 {
		t.Fatalf("preflight should be local: %v", err)
	}
	result, err := c.SummarizeBlocks(t.Context(), "zh", items)
	if err != nil || len(result.Groups) != len(items) || result.Usage == nil || result.Usage.Total != 113 {
		t.Fatalf("incomplete results: %+v, %v", result, err)
	}
	children := make([]Item, len(items))
	for i, group := range result.Groups {
		if len(group.IDs) != 1 || group.IDs[0] != i+1 || group.Title != fmt.Sprintf("Change %d", i+1) {
			t.Fatalf("wrong ID or title %+v", group)
		}
		children[i] = Item{ID: i + 1, Label: group.Title, Evidence: group.Impact}
	}
	got, err := c.Merge(t.Context(), "en", children)
	if err != nil || len(got.Groups) != 2 || !reflect.DeepEqual(got.Groups[0].IDs, []int{4, 1, 5}) || got.Usage == nil || got.Usage.Total != 113 || calls.Load() != 2 {
		t.Fatalf("unexpected merge: %+v, %v", got, err)
	}
}

func TestBatchCoverage(t *testing.T) {
	for n := 1; n <= MaxItems; n++ {
		var leaves, merged [][]int
		for i := 1; i <= n; i++ {
			leaves = append(leaves, []int{i})
			if (i-1)%4 == 0 {
				merged = append(merged, nil)
			}
			merged[len(merged)-1] = append(merged[len(merged)-1], i)
		}
		if _, err := blocks.decodeResponse([]byte(groupReply(t, leaves...)), n); err != nil {
			t.Fatalf("%d leaf IDs: %v", n, err)
		}
		if n > 4 {
			if _, err := merge.decodeResponse([]byte(groupReply(t, merged...)), n); err != nil {
				t.Fatalf("%d merge IDs: %v", n, err)
			}
			reply := modelReply(t, map[string][]Group{"groups": testGroups(leaves...), "topics": testGroups(merged...)})
			if _, err := tree.decodeResponse([]byte(reply), n); err != nil {
				t.Fatalf("%d tree IDs: %v", n, err)
			}
		}
	}
	for _, tc := range []struct {
		op    operation
		n     int
		parts [][]int
	}{
		{blocks, 3, [][]int{{1}, {2, 3}}},
		{blocks, 3, [][]int{{1}, {1}, {3}}},
		{merge, 6, [][]int{{1, 2, 3, 4, 5}, {6}}},
		{merge, 5, [][]int{{1, 2}, {3, 4}}},
		{merge, 5, [][]int{{1, 2}, {3, 4, 5, 2}}},
		{merge, 5, [][]int{{1}, {2}, {3}, {4}, {5}}},
	} {
		result, err := tc.op.decodeResponse([]byte(groupReply(t, tc.parts...)), tc.n)
		if err != errGroups || result.Groups != nil || result.Usage == nil || result.Usage.Total != 113 {
			t.Fatalf("expected rejected groups with usage for %v: %+v, %v", tc.parts, result, err)
		}
	}
}

func TestTreeRejectsIncompletePartitions(t *testing.T) {
	leaves := testGroups([]int{1}, []int{2}, []int{3}, []int{4}, []int{5}, []int{6})
	topics := testGroups([]int{1, 2, 3}, []int{4, 5, 6})
	for _, bad := range []map[string][]Group{
		{"groups": leaves},
		{"topics": topics},
		{"groups": leaves[:5], "topics": topics},
		{"groups": leaves, "topics": testGroups([]int{1}, []int{2, 3, 4, 5, 6})},
		{"groups": leaves, "topics": testGroups([]int{1, 2, 3}, []int{3, 4, 5})},
		{"groups": leaves, "topics": testGroups([]int{1, 2}, []int{3, 4, 5})},
		{"groups": leaves, "topics": {topics[0], {IDs: topics[1].IDs, Title: "x", Impact: "bad\ntext"}}},
		{"groups": leaves, "topics": topics, "other": nil},
	} {
		result, err := tree.decodeResponse([]byte(modelReply(t, bad)), 6)
		if err != errGroups || result.Groups != nil || result.Topics != nil || result.Usage == nil || result.Usage.Total != 113 {
			t.Fatalf("invalid tree must return only usage: %+v, %v", result, err)
		}
	}
	if _, err := blocks.decodeResponse([]byte(modelReply(t, map[string][]Group{"groups": leaves, "topics": nil})), 6); err != errGroups {
		t.Fatal("unexpected field accepted in block-only response")
	}
}

func TestBatchEstimate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("estimate or invalid input reached network") }))
	defer server.Close()
	c := mustClient(t, server.URL, "")
	for _, n := range []int{0, 1, 2, 3, 4, MaxItems + 1} {
		items := batchItems(n)
		if _, err := c.Merge(t.Context(), "zh", items); err != errInput {
			t.Fatalf("accepted %d merge inputs", n)
		}
		if _, err := c.Estimate("zh", items, true); err != errInput {
			t.Fatalf("estimated %d merge inputs", n)
		}
		if n >= 2 && n <= 4 {
			continue // Small inputs are valid for TREE, but not a standalone merge.
		}
		if _, err := c.SummarizeTree(t.Context(), "en", items); err != errInput {
			t.Fatalf("accepted %d tree inputs", n)
		}
		if _, err := c.EstimateTree("zh", items); err != errInput {
			t.Fatalf("estimated %d tree inputs", n)
		}
	}
	estimate := func(items []Item, merging bool) int {
		t.Helper()
		total, err := c.Estimate("zh", items, merging)
		if err != nil || total <= 0 {
			t.Fatalf("estimate %d: %v", total, err)
		}
		return total
	}
	items := batchItems(MaxItems)
	base := estimate(items, false)
	if estimate(items, true) >= base {
		t.Fatal("merge should reserve fewer output groups")
	}
	items[0].Evidence += strings.Repeat("a", 3000)
	if got := estimate(items, false) - base; got != 1000 {
		t.Fatalf("ASCII estimate delta %d", got)
	}
	items[0].Evidence += strings.Repeat("字", 1000)
	if got := estimate(items, false) - base; got != 2500 {
		t.Fatalf("mixed estimate delta %d", got)
	}
	items[0].Evidence += strings.Repeat("\n", 300)
	if got := estimate(items, false) - base; got <= 2600 {
		t.Fatalf("missing JSON escape overhead: %d", got)
	}
	items[0].ID = 2
	if _, err := c.Estimate("en", items, false); err != errInput {
		t.Fatal("duplicate input ID accepted")
	}
	if _, err := c.SummarizeBlocks(t.Context(), "en", items); err != errInput {
		t.Fatal("duplicate block ID submitted")
	}
}
