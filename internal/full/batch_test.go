package full

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lvdousha26/diffrail/internal/provider"
)

func keysForReview(n int) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	return keys
}

func TestSingleRequestTree(t *testing.T) {
	client := reuseClient(t)
	for n := 1; n <= provider.MaxItems; n++ {
		memo := &Memo{}
		j := New(client, "en", 0, memo)
		keys := keysForReview(n)
		fresh := planKeys(t, j, keys, 0)
		if j.Strategy != "tree" || j.Estimate != j.NextCost || j.NextCost == 0 {
			t.Fatalf("unexpected plan for %d leaves: %+v", n, j.Progress)
		}
		p, err := j.Step(t.Context(), 0, j.Estimate-1)
		if err != nil || p.Phase != "budget" || p.Calls != 0 {
			t.Fatalf("underfunded tree: %+v %v", p, err)
		}
		p, err = j.Step(t.Context(), 0, j.Estimate)
		if err != nil || p.Phase != "done" || p.Calls != 1 || p.Covered != n || p.Spent != 9 {
			t.Fatalf("one call did not cover %d leaves: %+v %v", n, p, err)
		}
		verifyTree(t, j.Roots(), fresh)
		for i, leaf := range fresh {
			if leaf.Title != fmt.Sprintf("Change %d %d", i, i+1) {
				t.Fatalf("leaf %d mapped to wrong source: %q", i, leaf.Title)
			}
		}
		reopen := New(client, "en", 0, memo)
		slices.Reverse(keys)
		verify := planKeys(t, reopen, keys, 100)
		if reopen.Strategy != "cached" || reopen.Reused != n || reopen.Estimate != 0 {
			t.Fatalf("tree not reusable: %+v", reopen.Progress)
		}
		verifyTree(t, reopen.Roots(), verify)
	}
}

func TestTreeByteBoundary(t *testing.T) {
	for _, extra := range []int{0, 1} {
		j := New(&provider.Client{}, "en", 0, &Memo{})
		for i := range 6 {
			size := batchBytes/6 - 1 // subtract the one-byte label
			if i == 5 {
				size += extra
			}
			addBlock(t, j, strconv.Itoa(i), strings.Repeat("a", size))
		}
		j.Total = 6
		p, err := j.Plan(t.Context(), nil, "all", nil)
		if err != nil || len(j.queue) != 1+extra || (p.Strategy == "tree") != (extra == 0) {
			t.Fatalf("wrong strategy at %d bytes: %+v %v", batchBytes+extra, p, err)
		}
	}
}

func TestIncompleteTreeRequiresExplicitRetry(t *testing.T) {
	var calls atomic.Int32
	client := fullClient(t, func(w http.ResponseWriter, r *http.Request, items []provider.Item, system string) bool {
		if calls.Add(1) != 1 {
			if !strings.HasPrefix(system, "MERGE.") || len(items) != 5 {
				t.Error("expected only a merge for the missing topics")
			}
			for _, item := range items {
				if item.Label != "Edit" || item.Evidence != "Behavior" {
					t.Error("retry included evidence other than validated summaries")
				}
			}
			return false
		}
		if !strings.HasPrefix(system, "TREE.") {
			t.Error("expected one tree request")
		}
		// Valid leaves and billable usage survive a missing topics field.
		var leaves []string
		for _, item := range items {
			leaves = append(leaves, fmt.Sprintf(`{"ids":[%d],"title":"Edit","impact":"Behavior"}`, item.ID))
		}
		content := `{"groups":[` + strings.Join(leaves, ",") + `]}`
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":67}}`, content)
		return true
	})
	j := New(client, "en", 0, &Memo{})
	planKeys(t, j, keysForReview(5), 0)
	p, err := j.Step(t.Context(), 0, 0)
	if err != nil || p.Phase != "error" || p.Spent != 67 || p.Failed != 0 || p.Covered != 5 || len(j.memo.entries) != 5 || calls.Load() != 1 ||
		j.Roots() != nil || len(j.queue) != 0 || j.memo.HasHistory("") || p.NextCost == 0 {
		t.Fatalf("lost valid leaves or accepted an incomplete tree: %+v %v", p, err)
	}
	if replay, err := j.Step(t.Context(), 0, 0); err != nil || p != replay || calls.Load() != 1 {
		t.Fatalf("replay retried the request: %+v %v", replay, err)
	}
	if pause, err := j.Step(t.Context(), p.Cursor, p.Spent+p.NextCost-1); err != nil || pause.Phase != "budget" || calls.Load() != 1 {
		t.Fatalf("unfunded retry: %+v %v", pause, err)
	}
	p, err = j.Step(t.Context(), p.Cursor, p.Spent+p.NextCost)
	if err != nil || p.Phase != "done" || p.Spent != 76 || p.Covered != 5 || p.Failed != 0 || calls.Load() != 2 {
		t.Fatalf("explicit retry failed: %+v %v", p, err)
	}
}

func TestRepairTreeLeavesByOriginalID(t *testing.T) {
	var calls atomic.Int32
	client := fullClient(t, func(w http.ResponseWriter, r *http.Request, items []provider.Item, system string) bool {
		var groups string
		switch calls.Add(1) {
		case 1:
			if !strings.HasPrefix(system, "TREE.") || len(items) != 6 || items[0].Label != "0 [calls #6]" {
				t.Error("initial tree lost a relationship")
			}
			// Leaf 4 is ambiguous. Leave 1 missing, so a stale relation
			// attached to it would refer to a nonexistent retry ID.
			groups = `{"ids":[6],"title":"Six","impact":"Callee"},{"ids":[4,1],"title":"Pair","impact":"Invalid"},{"ids":[3],"title":"Three","impact":"Third"},{"ids":[5],"title":"Five","impact":"Fifth"},{"ids":[2],"title":"Two","impact":"Second"}`
		case 2:
			if !strings.HasPrefix(system, "BLOCKS.") || len(items) != 2 || items[0].ID != 1 || items[1].ID != 2 ||
				items[0].Label != "0" || items[1].Label != "3" || !strings.Contains(items[0].Evidence, "CaptureInvoice") {
				t.Errorf("bad retry mapping: %+v", items)
			}
			groups = `{"ids":[2],"title":"Four","impact":"Fourth"}`
		case 3:
			if !strings.HasPrefix(system, "BLOCKS.") || len(items) != 1 || items[0].ID != 1 || items[0].Label != "0" {
				t.Errorf("repeated an accepted leaf: %+v", items)
			}
			return false
		case 4:
			if !strings.HasPrefix(system, "MERGE.") || len(items) != 6 || !strings.HasSuffix(items[0].Label, " [calls #6]") {
				t.Errorf("missing original relations at merge: %+v", items)
			}
			return false
		default:
			t.Error("extra request")
			return false
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"total_tokens":33}}`, `{"groups":[`+groups+`]}`)
		return true
	})
	j := New(client, "en", 0, &Memo{})
	fresh := planRelated(t, j, 6, "")
	for i, failed := range []int{2, 1} {
		cost := j.NextCost
		p, err := j.Step(t.Context(), j.Cursor, j.Spent+cost)
		if err != nil || p.Phase != "error" || p.Covered != 6-failed || p.Failed != failed || p.Spent != 33*(i+1) ||
			p.NextCost <= 0 || p.NextCost >= cost || p.Calls != i+1 || p.Strategy != "batch" || len(j.queue) != 1 {
			t.Fatalf("incorrect partial progress: %+v %v", p, err)
		}
		if resumed, err := j.Plan(t.Context(), nil, "all", nil); err != nil || resumed.Cursor != p.Cursor || resumed.Covered != p.Covered {
			t.Fatalf("lost partial results after pausing: %+v %v", resumed, err)
		}
		if replay, err := j.Step(t.Context(), p.Cursor-1, 0); err != nil || replay != p || int(calls.Load()) != i+1 {
			t.Fatal("replaying an old cursor retried valid work")
		}
		if pause, err := j.Step(t.Context(), p.Cursor, p.Spent+p.NextCost-1); err != nil || pause.Phase != "budget" || pause.Spent != p.Spent || int(calls.Load()) != i+1 {
			t.Fatalf("unfunded retry: %+v %v", pause, err)
		}
	}
	if p, err := j.Step(t.Context(), j.Cursor, j.Spent+j.NextCost); err != nil || p.Phase != "merge" || p.Covered != 6 || p.Failed != 0 {
		t.Fatalf("failed to complete partial leaves: %+v %v", p, err)
	}
	if p, err := j.Step(t.Context(), j.Cursor, 0); err != nil || p.Phase != "done" || p.Spent != 84 || p.Usage.Total != 84 || calls.Load() != 4 {
		t.Fatalf("failed to merge after repair: %+v %v", p, err)
	}
	verifyTree(t, j.Roots(), fresh)
	for i, want := range []string{"Change 0 1", "Two", "Three", "Four", "Five", "Six"} {
		if fresh[i].Title != want {
			t.Errorf("incorrect source at %d: %q instead of %q", i, fresh[i].Title, want)
		}
	}
}

func TestParallelRetryAndBudget(t *testing.T) {
	var calls atomic.Int32
	ready := make(chan struct{})
	lastFailed := make(chan struct{})
	client := fullClient(t, func(w http.ResponseWriter, r *http.Request, items []provider.Item, system string) bool {
		n := calls.Add(1)
		if n > 3 {
			return false
		}
		// No response can complete until all three requests are in flight.
		if n == 3 {
			close(ready)
		}
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			t.Error("three requests did not overlap")
		}
		switch items[0].Label {
		case "0":
			select {
			case <-lastFailed:
			case <-time.After(3 * time.Second):
				t.Error("last packet did not finish before the first")
			}
		case "12":
			return false
		case "24":
			defer close(lastFailed)
		}
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	})
	j := New(client, "en", 0, &Memo{})
	fresh := planKeys(t, j, keysForReview(37), 0)
	first, third := j.queue[0].cost, j.queue[2].cost
	p, err := j.Step(t.Context(), 0, 0)
	if err != nil || p.Strategy != "batch" || p.Phase != "error" || p.Failed != 24 || p.Covered != 12 ||
		p.Spent != first+third+9 || p.Unknown != 2 || p.NextCost != first || calls.Load() != 3 {
		t.Fatalf("wrong accounting for a partial failure: %+v %v", p, err)
	}
	for i, label := range []string{"0", "24", "36"} {
		if j.queue[i].nodes[0].key != label {
			t.Fatal("retry queue lost scan order or retained a successful packet")
		}
	}
	p, err = j.Step(t.Context(), p.Cursor, p.Spent+first+third-1)
	if err != nil || p.Calls != 4 || p.Failed != 12 || p.Covered != 24 || p.NextCost != third {
		t.Fatalf("narrow retry budget failed: %+v %v", p, err)
	}
	p, err = j.Step(t.Context(), p.Cursor, p.Spent+third+j.queue[1].cost)
	if err != nil || p.Phase != "merge" || p.Calls != 6 || p.Failed != 0 || p.Covered != 37 || p.Error != "" {
		t.Fatalf("could not resume failed packets: %+v %v", p, err)
	}
	for i, leaf := range fresh {
		if leaf.Title != fmt.Sprintf("Change %d %d", i, i%provider.MaxItems+1) {
			t.Fatalf("wrong source for packet leaf %d: %q", i, leaf.Title)
		}
	}
}

func TestCancelConcurrentRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var calls atomic.Int32
	client := fullClient(t, func(w http.ResponseWriter, r *http.Request, items []provider.Item, system string) bool {
		n := calls.Add(1)
		if n > 3 {
			return false
		}
		if n == 3 {
			cancel()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("model request did not stop")
		}
		return true
	})
	j := New(client, "en", 0, &Memo{})
	planKeys(t, j, keysForReview(25), 0)
	reserved := j.estimate
	if _, err := j.Step(ctx, 0, 0); err != context.Canceled {
		t.Fatalf("expected concurrent cancellation, got %v", err)
	}
	p, err := j.Plan(t.Context(), nil, "all", nil)
	if err != nil || p.Calls != 3 || p.Unknown != 3 || p.Spent != reserved || p.Covered != 0 {
		t.Fatalf("interrupted requests lost their reservation: %+v %v", p, err)
	}
	p, err = j.Step(t.Context(), p.Cursor, 0)
	if err != nil || p.Calls != 6 || p.Covered != 25 || p.Phase != "merge" {
		t.Fatalf("could not resume interrupted packets: %+v %v", p, err)
	}
}
