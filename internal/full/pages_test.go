package full

import (
	"math"
	"slices"
	"testing"

	"github.com/lvdousha26/diffrail/internal/outline"
)

func checkPages(t *testing.T, nodes, want []*Node) {
	t.Helper()
	pages := (len(want) + 3) / 4
	// Visit backwards so a test cannot accidentally rely on a shared cursor.
	for page := pages - 1; page >= 0; page-- {
		got, total, err := Page(nodes, page)
		expected := want[page*4 : min(len(want), (page+1)*4)]
		if err != nil || total != pages || !slices.Equal(got, expected) || cap(got) > 4 {
			t.Fatalf("page %d: got %v of %d pages, want %v of %d: %v", page, got, total, expected, pages, err)
		}
	}
	for _, page := range []int{-1, pages, math.MaxInt} {
		got, total, err := Page(nodes, page)
		if err != outline.ErrPage || got != nil || total != 0 {
			t.Fatalf("unexpected result for page %d: %v, %d, %v", page, got, total, err)
		}
	}
}

func TestPageOrder(t *testing.T) {
	// Identical text still represents separate occurrences in the source.
	var leaves []*Node
	for range 10 {
		leaves = append(leaves, &Node{key: "same"})
	}
	checkPages(t, nil, nil)
	checkPages(t, leaves[:1], leaves[:1])
	checkPages(t, leaves[:4], leaves[:4])
	nested := branch("Middle", "Effect", []*Node{
		leaves[1], branch("Spans two pages", "Effect", leaves[2:6]), leaves[6],
	})
	nodes := []*Node{leaves[0], nested, branch("End", "Effect", leaves[7:9]), leaves[9]}
	checkPages(t, nodes, leaves)
	checkPages(t, nested.Children, leaves[1:7])
}

func TestPageAtMaximumDepth(t *testing.T) {
	root := &Node{}
	want := []*Node{root}
	for range maxTreeHeight {
		leaf := &Node{}
		want = append(want, leaf)
		root = branch("Next", "Effect", []*Node{root, leaf})
	}
	checkPages(t, []*Node{root}, want)
}
