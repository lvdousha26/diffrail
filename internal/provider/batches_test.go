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

func groupReply(t *testing.T, parts ...[]int) string {
	t.Helper()
	groups := make([]Group, len(parts))
	for i, ids := range parts {
		groups[i] = Group{Title: fmt.Sprintf("Change %d", ids[0]), Impact: "Requests end sooner.", IDs: ids}
	}
	content, err := json.Marshal(map[string][]Group{"groups": groups})
	if err != nil {
		t.Fatal(err)
	}
	return envelope(string(content), "stop")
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

func TestBatchEstimate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("estimate or invalid input reached network") }))
	defer server.Close()
	c := mustClient(t, server.URL, "")
	for _, n := range []int{0, 1, 4, MaxItems + 1} {
		items := batchItems(n)
		if _, err := c.Merge(t.Context(), "zh", items); err != errInput {
			t.Fatalf("accepted %d merge inputs", n)
		}
		if _, err := c.Estimate("zh", items, true); err != errInput {
			t.Fatalf("estimated %d merge inputs", n)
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
