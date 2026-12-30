package outline

import (
	"strings"
	"testing"
)

func TestSourceKeepsNavigationAndHunkBoundaries(t *testing.T) {
	r, scope := fixture(t, map[string]string{"b": "old1\nsame\nold2\n"}, map[string]string{
		"a": strings.Repeat("do not return a partial prefix\n", pageSize+1) + "\xff",
		"b": "new1\nsame\nnew2\n",
	})
	unreadable, err := Source(t.Context(), r, "all", scope, 0, 0)
	if err != nil || !unreadable.Unavailable || unreadable.Files != 2 || unreadable.Total != 0 || len(unreadable.Lines) != 0 {
		t.Fatalf("invalid source page: %+v error: %v", unreadable, err)
	}
	next := pageAt(t, r, scope, 1, 0)
	if len(next.Lines) != 4 || !next.Lines[0].Hunk || !next.Lines[2].Hunk || next.Lines[1].Hunk || next.Lines[3].Hunk {
		t.Fatalf("expected two separate replacements, got %+v", next.Lines)
	}
}
