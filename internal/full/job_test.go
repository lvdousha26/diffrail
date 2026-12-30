package full

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
)

func TestBatchSizeConverges(t *testing.T) {
	// A suffix is itself a smaller valid input. Reuse its result to check
	// every possible tree width in linear time, including the worst case
	// where each merge produces all four permitted parents.
	batches := make([]int, maxBlocks+1)
	depth := make([]int, maxBlocks+1)
	for n := 5; n <= maxBlocks; n++ {
		size := batchSize(n)
		tail := n - size
		if size < 5 || size > provider.MaxItems || tail < 0 || tail > 0 && tail < 5 {
			t.Fatalf("%d nodes split into %d and an invalid remainder of %d", n, size, tail)
		}
		batches[n] = 1 + batches[tail]
		parents := 4 * batches[n]
		if parents >= n || batches[n] != (n+provider.MaxItems-1)/provider.MaxItems {
			t.Fatalf("%d nodes require %d merges and produce up to %d parents", n, batches[n], parents)
		}
		depth[n] = 1 + depth[parents]
		if depth[n] > 10 {
			t.Fatalf("%d nodes take %d levels to reach four topics", n, depth[n])
		}
	}
}

func TestMemoBoundAndIsolation(t *testing.T) {
	var first, second Memo
	original := []provider.Group{{Title: "original"}}
	updated := []provider.Group{{Title: "updated"}}
	first.put("0", original)
	first.put("0", updated)
	const capacity = 2 * maxBlocks
	for i := 1; i < capacity; i++ {
		first.put(strconv.Itoa(i), original)
	}
	if got := first.get("0"); len(got) != 1 || got[0].Title != "updated" || second.get("0") != nil {
		t.Fatal("an update evicted a live entry or escaped its credential's memo")
	}
	first.put("extra", original)
	if len(first.entries) != capacity || first.get("0") != nil || first.get("1") == nil || first.get("extra") == nil {
		t.Fatal("bounded cache failed to evict exactly its oldest entry")
	}
}

func TestCachedMergeUsesCurrentNodes(t *testing.T) {
	j := New(&provider.Client{}, "zh", 0, &Memo{})
	for i := range 5 {
		j.level = append(j.level, &Node{Title: strconv.Itoa(i), Impact: "effect"})
	}
	_, key := j.mergeInput()
	j.memo.put(key, []provider.Group{{IDs: []int{4, 1, 2, 3}}, {IDs: []int{5}}})
	last := &Node{Title: "4", Impact: "different effect"}
	j.level[4] = last
	if _, changed := j.mergeInput(); changed == key {
		t.Fatal("a changed impact hit the old merge cache")
	}
	last.Impact = "effect"
	j.level[3].Detail = outline.Detail{Added: 9, Deleted: 2}
	if err := j.prepare(); err != nil {
		t.Fatal(err)
	}
	roots := j.Roots()
	if len(roots) != 2 || roots[1] != last || len(roots[0].Children) != 4 ||
		roots[0].Detail.Added != 9 || roots[0].Detail.Deleted != 2 || j.NextCost != 0 {
		t.Fatal("cached merge did not preserve the new source metadata and singleton node")
	}
}

func addBlock(t *testing.T, j *Job, key, text string) {
	t.Helper()
	block := outline.Block{Key: key, Item: provider.Item{Label: key, Evidence: text}}
	if err := j.add(j, block); err != nil {
		t.Fatal(err)
	}
}

func TestPacketRoundTripAndLimits(t *testing.T) {
	j := New(&provider.Client{}, "en", 0, &Memo{})
	small, large := "+\"中文\" <>&\n-\\", strings.Repeat("x", batchBytes/3)
	for i := range provider.MaxItems + 3 {
		text := small
		if i >= provider.MaxItems {
			text = large
		}
		addBlock(t, j, strconv.Itoa(i), text)
	}
	if err := j.flush(j); err != nil || len(j.queue) != 3 {
		t.Fatalf("batch count %d: %v", len(j.queue), err)
	}
	var index, estimate, packed int
	for i, want := range []int{provider.MaxItems, 2, 1} {
		p := j.queue[i]
		items, err := p.unpack()
		if err != nil || len(items) != want || p.cost <= 0 {
			t.Fatalf("packet %d contains %d items, cost %d: %v", i, len(items), p.cost, err)
		}
		for k, item := range items {
			if item.ID != k+1 || item.Label != strconv.Itoa(index) || p.nodes[k] != j.level[index] ||
				i == 0 && item.Evidence != small || i > 0 && item.Evidence != large {
				t.Fatalf("packet %d lost or reordered block %d", i, index)
			}
			index++
		}
		estimate += p.cost
		packed += len(p.data)
	}
	if estimate != j.estimate || packed != j.packed || len(j.items) != 0 {
		t.Fatal("packet totals or buffer reset are inconsistent")
	}
	for _, damaged := range []packet{{data: []byte("corrupt")}, {data: j.queue[0].data}} {
		if _, err := damaged.unpack(); err == nil {
			t.Fatal("accepted a damaged packet or mismatched source count")
		}
	}
	addBlock(t, j, "overflow", "text")
	j.packed = maxPacked
	if err := j.flush(j); !errors.Is(err, ErrLimit) || len(j.queue) != 3 {
		t.Fatalf("packed byte limit not enforced: %v", err)
	}
	j.level = make([]*Node, maxBlocks)
	if err := j.add(j, outline.Block{}); !errors.Is(err, ErrLimit) {
		t.Fatalf("block limit not enforced: %v", err)
	}
}

func TestStepAccountingAndCursor(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		usage := `{"prompt_tokens":7,"completion_tokens":3}`
		if calls.Add(1) == 1 {
			usage = `{"total_tokens":-1}`
		}
		fmt.Fprintf(w, `{"usage":%s,"choices":[{"finish_reason":"stop","message":{"content":"{\"groups\":[{\"title\":\"Edit\",\"impact\":\"Effect\",\"ids\":[1]}]}"}}]}`, usage)
	}))
	defer server.Close()
	client, err := provider.New(server.URL, "mock", "")
	if err != nil {
		t.Fatal(err)
	}
	j := New(client, "en", 0, &Memo{})
	if _, err := j.Step(t.Context(), 0, 0); !errors.Is(err, ErrNotReady) {
		t.Fatal("step accepted before planning")
	}
	for _, key := range []string{"first", "second"} {
		addBlock(t, j, key, "+value")
		if err := j.flush(j); err != nil {
			t.Fatal(err)
		}
	}
	j.ready, j.Total = true, 2
	if err := j.prepare(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := j.Step(ctx, 0, 0); !errors.Is(err, context.Canceled) || j.Cursor != 0 || j.Spent != 0 {
		t.Fatal("cancellation before dispatch must not spend or advance")
	}
	if _, err := j.Step(t.Context(), 1, 0); !errors.Is(err, ErrNotReady) || calls.Load() != 0 {
		t.Fatal("future cursor was accepted")
	}
	cost := j.NextCost
	p, err := j.Step(t.Context(), 0, cost)
	if err != nil || p.Unknown != 1 || p.Spent != cost || p.Usage.Total != 0 || p.Covered != 1 || j.Roots() != nil {
		t.Fatalf("unknown usage should reserve the estimate without reporting fake tokens: %+v %v", p, err)
	}
	limit := cost + p.NextCost
	paused, err := j.Step(t.Context(), p.Cursor, limit-1)
	if err != nil || paused.Phase != "budget" || paused.Cursor != p.Cursor || calls.Load() != 1 {
		t.Fatalf("budget failed to include the estimated first call: %+v %v", paused, err)
	}
	done, err := j.Step(t.Context(), p.Cursor, limit)
	if err != nil || done.Phase != "done" || done.Spent != cost+10 || done.Calls != 2 || done.Unknown != 1 ||
		done.Usage != (provider.Usage{Prompt: 7, Completion: 3, Total: 10}) || len(j.queue) != 0 {
		t.Fatalf("incorrect final accounting: %+v %v", done, err)
	}
	for _, cursor := range []int{0, done.Cursor} {
		if got, err := j.Step(t.Context(), cursor, 0); err != nil || got != done || calls.Load() != 2 {
			t.Fatalf("replayed result at cursor %d: %+v %v", cursor, got, err)
		}
	}
}
