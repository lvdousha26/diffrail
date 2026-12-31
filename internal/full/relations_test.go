package full

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Put a caller and its definition at opposite ends of the scan. A fresh
// request and an incremental one must both use the current source pointers.
func planRelated(t *testing.T, j *Job, count int, edit string) []*Node {
	t.Helper()
	for i := range count {
		b := outline.Block{
			Key:    strconv.Itoa(i),
			Detail: outline.Detail{Path: fmt.Sprintf("misc/%d.go", i), Added: 1, Files: 1},
			Item:   provider.Item{Label: strconv.Itoa(i), Evidence: "+const unrelated = 0"},
		}
		switch i {
		case 0:
			b.Key += edit
			b.Detail.Path = "checkout/submit.go"
			b.Item.Evidence = "+ledger.CaptureInvoice(" + edit + ")"
		case count - 1:
			b.Detail.Path = "ledger/receipts.go"
			b.Item.Evidence = "+func CaptureInvoice() {}"
		}
		if err := j.add(j, b); err != nil {
			t.Fatal(err)
		}
	}
	fresh := slices.Clone(j.level)
	j.Total, j.Covered, j.Reused = count, j.reused, j.reused
	if _, err := j.Plan(t.Context(), nil, "all", nil); err != nil {
		t.Fatal(err)
	}
	return fresh
}

func TestRelatedTreeKeepsIDsAndBudget(t *testing.T) {
	client := reuseClient(t)
	j := New(client, "en", 0, &Memo{})
	fresh := planRelated(t, j, 6, "")
	items, err := j.queue[0].unpack()
	if err != nil || items[0].Label != "0" || treeInput(items, j.queue[0].nodes)[0].Label != "0 [calls #6]" {
		t.Fatalf("missing or invalid relation: %+v %v", items, err)
	}
	for i, item := range items {
		if item.ID != i+1 || j.queue[0].nodes[i] != fresh[i] || j.level[i] != fresh[i] {
			t.Fatal("TREE relation moved the source of a leaf")
		}
	}
	base, err := client.EstimateTree("en", items)
	if err != nil || j.Estimate <= base || j.Estimate > base+128 {
		t.Fatalf("unexpected cost of one relation: base %d, total %d, error %v", base, j.Estimate, err)
	}
	if p, err := j.Step(t.Context(), 0, j.Estimate); err != nil || p.Phase != "done" || p.Calls != 1 {
		t.Fatalf("expected a single TREE request: %+v %v", p, err)
	}
	verifyTree(t, j.Roots(), fresh)

	// With no parents, use adjacency in the UI and spend no tokens on hints.
	small := New(client, "en", 0, &Memo{})
	leaves := planRelated(t, small, 4, "")
	items, err = small.queue[0].unpack()
	if err != nil || items[0].Label != "0" || small.level[0] != leaves[0] || small.level[1] != leaves[3] {
		t.Fatalf("incorrect local ordering for four leaves: %+v %v", items, err)
	}
}

func TestRelatedMergeAcrossBatchesAndReuse(t *testing.T) {
	client, memo := reuseClient(t), &Memo{}
	const count = provider.MaxItems + 1
	run := func(edit string, reused, calls int) {
		t.Helper()
		j := New(client, "en", 0, memo)
		fresh := planRelated(t, j, count, edit)
		if j.Reused != reused {
			t.Fatalf("expected %d reused leaves: %+v", reused, j.Progress)
		}
		hinted := false
		for j.Phase != "done" {
			if j.Calls >= calls {
				t.Fatalf("unexpected extra call: %+v", j.Progress)
			}
			for i, item := range j.merge {
				if item.Evidence != j.level[i].Impact || strings.Contains(item.Label+item.Evidence, "CaptureInvoice") {
					t.Fatal("raw evidence leaked into MERGE")
				}
				if j.level[i] != fresh[0] {
					continue
				}
				for k, n := range j.level[:len(j.merge)] {
					if n == fresh[count-1] || slices.Contains(n.Children, fresh[count-1]) {
						hinted = strings.HasSuffix(item.Label, fmt.Sprintf(" [calls #%d]", k+1))
					}
				}
			}
			if _, err := j.Step(t.Context(), j.Cursor, 0); err != nil {
				t.Fatal(err)
			}
		}
		if j.Calls != calls || hinted != (calls > 0) {
			t.Fatalf("expected %d calls with shared caller and callee, got %d calls, hint %t", calls, j.Calls, hinted)
		}
		verifyTree(t, j.Roots(), fresh)
	}
	run("", 0, 4) // Two independent packets and two merges.
	run("", count, 0)
	run("buyer", count-1, 2) // One edit and a merge with the intact callee subtree.
}

func TestCachedReviewRebuildsRiskLocations(t *testing.T) {
	client, memo := reuseClient(t), &Memo{}
	for pass, line := range []int{4, 91} {
		// Only the line number changes, so the same summary can be reused.
		repo, err := review.NewStatic("migration", "patch", []review.StaticFile{{
			Path: "upgrade.sql", Added: 1, Status: "M",
			Changes: []review.Change{{New: line, Hunk: true, Text: "TRUNCATE TABLE reports;"}},
		}}, 0)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := repo.Scan(t.Context(), "all")
		if err != nil {
			t.Fatal(err)
		}
		j := New(client, "en", 0, memo)
		if p, err := j.Plan(t.Context(), repo, "all", snapshot.Files); err != nil || p.Reused != pass {
			t.Fatalf("unexpected reuse: %+v %v", p, err)
		}
		risks := j.Risks()
		if risks.Total != 1 || len(risks.Items) != 1 || risks.Items[0].New != line {
			t.Fatalf("missing or stale risk during planning: %+v", risks)
		}
		if p, err := j.Step(t.Context(), 0, 0); err != nil || p.Phase != "done" || p.Calls != 1-pass {
			t.Fatalf("unexpected extra work: %+v %v", p, err)
		}
	}
}
