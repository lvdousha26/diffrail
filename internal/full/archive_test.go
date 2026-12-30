package full

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/provider"
)

func TestArchiveRebindsLeaves(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	leaf := func(key, title string) *Node {
		n := &Node{key: key, Title: title, Impact: "结果不变"}
		n.Detail.Path, n.Detail.Old = "private.go", 999
		return n
	}
	for _, scope := range []string{"", "private.go"} {
		src := New(nil, "zh", 0, &Memo{}, scope)
		src.level = []*Node{
			branch("组合", "影响", []*Node{leaf(a, "第一处"), leaf(b, "第二处")}),
			leaf(a, "重复出现"),
		}
		src.remember()
		data, err := src.memo.Snapshot(scope)
		if err != nil || len(data) == 0 || bytes.Contains(data, []byte("private.go")) || bytes.Contains(data, []byte("999")) {
			t.Fatalf("invalid archive: %q %v", data, err)
		}
		m := &Memo{}
		if err := m.Restore(scope, data); err != nil {
			t.Fatal(err)
		}
		if got, err := m.Snapshot("other.go"); err != nil || got != nil {
			t.Fatal("archive leaked into another file")
		}
		j := New(&provider.Client{}, "zh", 0, m, scope)
		fresh := planKeys(t, j, []string{a, a, b}, 40)
		verifyTree(t, j.Roots(), fresh)
		if j.Reused != 3 || j.Estimate != 0 || j.Calls != 0 ||
			!reflect.DeepEqual(m.previous(scope).roots, src.memo.previous(scope).roots) {
			t.Fatalf("duplicate leaves lost their order or text: %+v", j.Progress)
		}
		partial := New(&provider.Client{}, "zh", 0, m, scope)
		planKeys(t, partial, []string{b, a, c}, 50)
		if partial.Reused != 2 || len(partial.queue) != 1 || len(partial.queue[0].nodes) != 1 ||
			partial.queue[0].nodes[0].key != c || partial.level[0].Title != "组合" {
			t.Fatalf("expected only the changed leaf in the queue: %+v", partial.Progress)
		}
	}
}

func TestRestoreRejectsInvalidTreesAtomically(t *testing.T) {
	key := strings.Repeat("a", 64)
	leaf := key + "\tTitle\tEffect\n"
	pair := "2\tPair\tEffect\n"
	data := "1\n" + leaf
	m := &Memo{}
	if err := m.Restore("", []byte(data)); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{
		"empty":           "",
		"no roots":        "0\n",
		"too many roots":  "5\n" + strings.Repeat(leaf, 5),
		"trailing":        data + leaf,
		"truncated":       data[:len(data)-1],
		"missing root":    "2\n" + leaf,
		"unary":           "1\n1\tTitle\tImpact\n" + leaf,
		"wide":            "1\n5\tTitle\tImpact\n" + strings.Repeat(leaf, 5),
		"missing child":   "1\n" + pair + leaf,
		"overdeep":        "1\n" + strings.Repeat(pair, maxTreeHeight+1) + strings.Repeat(leaf, maxTreeHeight+2),
		"short":           data[:2] + data[3:],
		"nonhex":          strings.Replace(data, "a", "x", 1),
		"empty impact":    strings.Replace(data, "Effect", "", 1),
		"oversized title": strings.Replace(data, "Title", strings.Repeat("a", 97), 1),
		"control":         strings.Replace(data, "Title", "Title\x00", 1),
		"invalid UTF-8":   strings.Replace(data, "Title", "Title\xff", 1),
	} {
		if err := m.Restore("", []byte(bad)); err == nil {
			t.Errorf("%s unexpectedly accepted", name)
		}
	}
	if err := m.Restore("", make([]byte, MaxSnapshotBytes+1)); err == nil {
		t.Fatal("oversized input accepted")
	}
	if got, err := m.Snapshot(""); err != nil || string(got) != data {
		t.Fatal("an invalid tree overwrote the last successful history")
	}
}

func TestArchiveCountsRepeatedLeaves(t *testing.T) {
	leaf := strings.Repeat("f", 64) + "\tA\tB\n"
	tree := leaf
	for width := 1; width < maxBlocks; width *= 2 {
		tree = "2\tA\tB\n" + tree + tree
	}
	m := &Memo{}
	if err := m.Restore("", []byte("1\n"+tree)); err != nil {
		t.Fatal(err)
	}
	if err := m.Restore("", []byte("2\n"+tree+leaf)); err == nil {
		t.Fatal("a repeated fingerprint bypassed the leaf limit")
	}
}
