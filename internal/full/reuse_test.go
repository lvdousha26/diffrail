package full

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Interleave the inputs so that a branch need not be a contiguous range.
func interleave(count, width int) []provider.Group {
	out := make([]provider.Group, width)
	for i := range count {
		g := &out[i%width]
		g.Title, g.Impact = fmt.Sprintf("Topic %d", i), "Combined effect"
		g.IDs = append(g.IDs, i+1)
	}
	return out
}

func reuseClient(t *testing.T) *provider.Client {
	t.Helper()
	return fullClient(t, nil)
}

func fullClient(t *testing.T, intercept func(http.ResponseWriter, *http.Request, []provider.Item, string) bool) *provider.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		var input struct{ Items []provider.Item }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 ||
			json.Unmarshal([]byte(req.Messages[1].Content), &input) != nil {
			t.Error("invalid summary request")
			return
		}
		n, system := len(input.Items), req.Messages[0].Content
		if intercept != nil && intercept(w, r, input.Items, system) {
			return
		}
		var groups []provider.Group
		tree := strings.HasPrefix(system, "TREE.")
		if tree || strings.Contains(system, "BLOCKS") {
			for _, item := range input.Items {
				// Distinct replies even for two occurrences of the same content.
				title := fmt.Sprintf("Change %s %d", item.Label, item.ID)
				groups = append(groups, provider.Group{Title: title, Impact: "Effect", IDs: []int{item.ID}})
			}
		} else {
			if n < 5 || n > provider.MaxItems || strings.Contains(req.Messages[1].Content, "source text") {
				t.Error("invalid merge width or evidence")
				return
			}
			if strings.Contains(req.Messages[1].Content, "fail-merge") {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			groups = interleave(n, (n+3)/4)
		}
		response := map[string]any{"groups": groups}
		if tree {
			slices.Reverse(groups)
			response["topics"] = interleave(n, (n+3)/4)
		}
		data, err := json.Marshal(response)
		if err != nil {
			t.Error(err)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":9}}`, string(data))
	}))
	t.Cleanup(server.Close)
	client, err := provider.New(server.URL, "mock", "")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// Give each rescan new locations and counts, even for matching keys.
func planKeys(t *testing.T, j *Job, keys []string, offset int) []*Node {
	t.Helper()
	file := review.File{Path: "same.go", Revision: strconv.Itoa(offset)}
	for i, key := range keys {
		line := offset + i + 1
		block := outline.Block{
			Key:    key,
			Scope:  outline.Scope{Files: []review.File{file}},
			Detail: outline.Detail{Path: file.Path, Files: 1, Old: line, New: line + 1, Added: line%3 + 1, Deleted: line % 2},
			Item:   provider.Item{Label: key, Evidence: "source text " + key},
		}
		if err := j.add(j, block); err != nil {
			t.Fatal(err)
		}
	}
	fresh := slices.Clone(j.level)
	j.Total, j.Covered, j.Reused = len(fresh), j.reused, j.reused
	j.Files, j.Scanned = 1, 1
	if p, err := j.Plan(t.Context(), nil, "all", []review.File{file}); err != nil || p.Phase != "ready" {
		t.Fatalf("failed to finish scan: %+v %v", p, err)
	}
	return fresh
}

func verifyTree(t *testing.T, roots, fresh []*Node) {
	t.Helper()
	if len(roots) < min(len(fresh), 2) || len(roots) > 4 {
		t.Fatalf("%d roots for %d blocks", len(roots), len(fresh))
	}
	missing := make(map[*Node]bool, len(fresh))
	for _, n := range fresh {
		missing[n] = true
	}
	var walk func(*Node) int
	walk = func(n *Node) int {
		if n.Title == "" || n.Impact == "" {
			t.Fatal("empty summary")
		}
		if len(n.Children) == 0 {
			if !missing[n] {
				t.Fatalf("stale or duplicate leaf %q", n.key)
			}
			delete(missing, n)
			return 0
		}
		if len(n.Children) < 2 || len(n.Children) > 4 || !n.Detail.Expandable {
			t.Fatal("invalid branch")
		}
		var height, added, deleted int
		for _, child := range n.Children {
			height = max(height, 1+walk(child))
			added += child.Detail.Added
			deleted += child.Detail.Deleted
		}
		if n.height != height || height > maxTreeHeight || n.Detail.Added != added || n.Detail.Deleted != deleted {
			t.Fatalf("stale totals or excess depth at %s: height=%d detail=%+v", n.Title, height, n.Detail)
		}
		return height
	}
	for _, n := range roots {
		walk(n)
	}
	if len(missing) != 0 {
		t.Fatalf("%d missing leaves", len(missing))
	}
}

func TestIncrementalReview(t *testing.T) {
	memo, client := &Memo{}, reuseClient(t)
	var offset int
	run := func(keys []string, changed, maxCalls int) *Job {
		t.Helper()
		offset += len(keys) + 1
		j := New(client, "en", 0, memo, "")
		fresh := planKeys(t, j, keys, offset)
		var pending int
		for _, p := range j.queue {
			pending += len(p.nodes)
		}
		if pending != changed || j.Reused != len(keys)-changed || j.Covered != j.Reused || j.Calls != 0 {
			t.Fatalf("wrong local coverage: %+v", j.Progress)
		}
		if maxCalls == 0 && (j.Estimate != 0 || j.NextCost != 0) {
			t.Fatalf("cache hit would cost %d", j.Estimate)
		}
		for {
			p, err := j.Step(t.Context(), j.Cursor, 0)
			if err != nil || p.Phase != "done" && p.Phase != "blocks" && p.Phase != "merge" || p.Calls > maxCalls {
				t.Fatalf("unexpected work: %+v %v", p, err)
			}
			if p.Phase == "done" {
				break
			}
		}
		if j.Covered != len(keys) || j.Total != len(keys) || j.Spent != j.Calls*9 {
			t.Fatalf("incorrect accounting: %+v", j.Progress)
		}
		verifyTree(t, j.Roots(), fresh)
		for _, root := range j.Roots() {
			sources := root.Sources()
			if len(sources) != 1 || sources[0].Files[0].Revision != strconv.Itoa(offset) {
				t.Fatal("topic retained a previous source file")
			}
		}
		return j
	}
	keys := make([]string, 121)
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	keys[1], keys[8], keys[17] = "same", "same", "same"
	first := run(keys, len(keys), 32)
	previous := memo.previous("")
	// Model output for repeated keys differs. Even without any FIFO entries,
	// both the wording and the complete semantic tree must survive a reorder.
	clear(memo.entries)
	slices.Reverse(keys)
	run(keys, 0, 0)
	if !reflect.DeepEqual(previous.roots, memo.previous("").roots) {
		t.Fatal("reordering lost a topic or changed duplicate summaries")
	}
	keys = append([]string{"new"}, keys...)
	if j := run(keys, 1, 2); j.Estimate >= first.Estimate {
		t.Fatal("prepending one hunk triggered a full merge")
	}
	keys = append([]string{"second"}, keys...)
	run(keys, 1, 2)
	keys[22], keys[71] = "edit-a", "edit-b"
	run(keys, 2, 6)
	keys = slices.Delete(keys, 51, 52)
	run(keys, 0, 4)
	// Reduce then increase the multiplicity of one identical hunk.
	index := slices.Index(keys, "same")
	keys = slices.Delete(keys, index, index+1)
	run(keys, 0, 4)
	keys = append(keys, "same")
	run(keys, 0, 1)
	run(keys, 0, 0)
}

func TestHistoryKeepsLastSuccessPerScope(t *testing.T) {
	memo, client := &Memo{}, reuseClient(t)
	leaf := func(key string) *Node { return &Node{key: key, Title: key, Impact: "Effect"} }
	repo := New(client, "en", 0, memo)
	repo.level = []*Node{branch("Pair", "Effect", []*Node{leaf("a"), leaf("b")}), leaf("c")}
	repo.remember()
	for _, path := range []string{"first.go", "second.go"} {
		file := New(client, "en", 0, memo, path)
		file.level = []*Node{leaf(path)}
		file.remember()
	}
	if len(memo.previous("first.go").roots) != 0 || len(memo.previous("second.go").roots) != 1 {
		t.Fatal("expected exactly the latest file history")
	}
	before := memo.previous("")
	partial := New(client, "en", 0, memo)
	planKeys(t, partial, []string{"a", "b", "c", "d", "e", "fail-merge"}, 1)
	if p, err := partial.Step(t.Context(), 0, 0); err != nil || p.Phase != "merge" {
		t.Fatalf("expected pending merge: %+v %v", p, err)
	}
	if p, err := partial.Step(t.Context(), partial.Cursor, 1); err != nil || p.Phase != "budget" {
		t.Fatalf("expected budget pause: %+v %v", p, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := partial.Step(ctx, partial.Cursor, 0); err != context.Canceled {
		t.Fatalf("expected cancellation: %v", err)
	}
	if p, err := partial.Step(t.Context(), partial.Cursor, 0); err != nil || p.Phase != "error" {
		t.Fatalf("expected failed merge: %+v %v", p, err)
	}
	if !reflect.DeepEqual(before.roots, memo.previous("").roots) {
		t.Fatal("partial work replaced the completed tree")
	}
	// Only one complete topic remains, so promote its two children for free.
	only := New(client, "en", 0, memo)
	fresh := planKeys(t, only, []string{"b", "a"}, 20)
	if only.Estimate != 0 || only.Reused != 2 || len(only.Roots()) != 2 {
		t.Fatalf("failed to promote the final surviving topic: %+v", only.Progress)
	}
	verifyTree(t, only.Roots(), fresh)
	if len(memo.previous("second.go").roots) != 1 {
		t.Fatal("repository scan evicted the file history")
	}
}

func TestSuccessiveEditsBoundDepth(t *testing.T) {
	memo := &Memo{}
	for count := 1; count <= 256; count++ {
		j := New(&provider.Client{}, "en", 0, memo)
		for i := range count {
			j.level = append(j.level, &Node{key: strconv.Itoa(i), Title: "Title", Impact: "Effect"})
		}
		fresh := slices.Clone(j.level)
		j.reuse()
		for len(j.level) > 4 {
			// At width five this nests the new leaf under the first root
			// while leaving all other topics alone, every single time.
			size := batchSize(len(j.level))
			j.combine(interleave(size, 4), size)
		}
		verifyTree(t, j.level, fresh)
		j.remember()
	}
}
