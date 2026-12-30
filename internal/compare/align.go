package compare

import (
	"context"
	"sort"
)

// A span replaces old[a:i] with new[b:j]. All offsets are zero-based.
type span struct{ a, i, b, j int }

func (s span) trim(old, next []string) span {
	for s.a < s.i && s.b < s.j && old[s.a] == next[s.b] {
		s.a++
		s.b++
	}
	for s.a < s.i && s.b < s.j && old[s.i-1] == next[s.j-1] {
		s.i--
		s.j--
	}
	return s
}

func (s span) cells() int64 {
	return int64(s.i-s.a+1) * int64(s.j-s.b+1)
}

const (
	maxMatrix = 1 << 18 // 512 KiB of uint16 cells, reused across gaps
	maxWork   = 1 << 22 // bound the total matrix work for one comparison
)

func edits(ctx context.Context, old, next []string) ([]span, error) {
	s := (span{0, len(old), 0, len(next)}).trim(old, next)
	if s.a == s.i || s.b == s.j {
		return []span{s}, nil
	}
	var anchors []pair
	if s.cells() > maxMatrix {
		var err error
		anchors, err = patience(ctx, old[s.a:s.i], next[s.b:s.j])
		if err != nil {
			return nil, err
		}
	}
	var out []span
	var table []uint16
	budget := int64(maxWork)
	a, b := s.a, s.b
	for k := 0; k <= len(anchors); k++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		i, j := s.i, s.j
		if k < len(anchors) {
			i, j = s.a+anchors[k].old, s.b+anchors[k].next
		}
		gap := (span{a, i, b, j}).trim(old, next)
		a, b = i+1, j+1
		if gap.a == gap.i || gap.b == gap.j {
			if gap.a != gap.i || gap.b != gap.j {
				out = append(out, gap)
			}
			continue
		}
		var matrix []uint16
		if n := gap.cells(); n <= maxMatrix && n <= budget {
			budget -= n
			if int64(cap(table)) < n {
				table = make([]uint16, n)
			}
			matrix = table[:n]
			clear(matrix)
		}
		var err error
		out, err = gap.align(ctx, old, next, matrix, out)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Use an exact longest common subsequence inside small gaps. In a large
// repetitive gap with no unique anchors, preserve equal lines at matching
// offsets and emit all remaining lines as replacements.
func (s span) align(ctx context.Context, old, next []string, matrix []uint16, out []span) ([]span, error) {
	width := s.j - s.b + 1
	if matrix != nil {
		for i := s.i - 1; i >= s.a; i-- {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for j := s.j - 1; j >= s.b; j-- {
				k := (i-s.a)*width + j - s.b
				if old[i] == next[j] {
					matrix[k] = 1 + matrix[k+width+1]
				} else {
					matrix[k] = max(matrix[k+1], matrix[k+width])
				}
			}
		}
	}
	a, b := s.a, s.b
	for i, j := s.a, s.b; i < s.i && j < s.j; {
		k := (i-s.a)*width + j - s.b
		switch {
		case old[i] == next[j]:
			if a < i || b < j {
				out = append(out, span{a, i, b, j})
			}
			i++
			j++
			a, b = i, j
		case matrix == nil:
			i++
			j++
		case matrix[k+width] >= matrix[k+1]:
			i++
		default:
			j++
		}
	}
	if a < s.i || b < s.j {
		out = append(out, span{a, s.i, b, s.j})
	}
	return out, nil
}

type pair struct{ old, next int }

// Patience alignment: select the longest increasing subsequence of lines
// that occur exactly once on each side, without a quadratic global table.
func patience(ctx context.Context, old, next []string) ([]pair, error) {
	index := make(map[string]int)
	for i, line := range old {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, seen := index[line]; seen {
			index[line] = -1
		} else {
			index[line] = i
		}
	}
	// Positive values are one-based positions. Zero means not found and
	// -1 means ambiguous.
	position := make([]int, len(old))
	for j, line := range next {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i, ok := index[line]; ok && i >= 0 {
			if position[i] == 0 {
				position[i] = j + 1
			} else {
				position[i] = -1
			}
		}
	}
	prev := make([]int, len(old))
	var tails []int
	for i, j := range position {
		if j <= 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		k := sort.Search(len(tails), func(k int) bool { return position[tails[k]] >= j })
		if k > 0 {
			prev[i] = tails[k-1]
		}
		if k == len(tails) {
			tails = append(tails, i)
		} else {
			tails[k] = i
		}
	}
	if len(tails) == 0 {
		return nil, nil
	}
	anchors := make([]pair, len(tails))
	i := tails[len(tails)-1]
	for k := len(anchors) - 1; k >= 0; k-- {
		anchors[k] = pair{i, position[i] - 1}
		i = prev[i]
	}
	return anchors, nil
}
