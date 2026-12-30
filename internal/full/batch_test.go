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
		if !strings.HasPrefix(system, "TREE.") {
			t.Error("changed strategy on retry")
		}
		if calls.Add(1) != 1 {
			return false
		}
		// Report the charge but never count incomplete trees as coverage.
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
	if err != nil || p.Phase != "error" || p.Spent != 67 || p.Failed != 5 || p.Covered != 0 || len(j.memo.entries) != 0 || calls.Load() != 1 {
		t.Fatalf("invalid tree incorrectly accepted or retried: %+v %v", p, err)
	}
	if replay, err := j.Step(t.Context(), 0, 0); err != nil || p != replay || calls.Load() != 1 {
		t.Fatalf("replay retried the request: %+v %v", replay, err)
	}
	p, err = j.Step(t.Context(), p.Cursor, 0)
	if err != nil || p.Phase != "done" || p.Spent != 76 || p.Covered != 5 || p.Failed != 0 || calls.Load() != 2 {
		t.Fatalf("explicit retry failed: %+v %v", p, err)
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
