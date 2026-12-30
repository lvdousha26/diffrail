package full

import "github.com/lvdousha26/diffrail/internal/outline"

const leavesPerPage = 4

// Page returns one zero-based page of leaves in topic order and the number
// of pages. Count the remaining leaves without retaining another tree index.
func Page(nodes []*Node, page int) ([]*Node, int, error) {
	if page < 0 || page > (maxBlocks-1)/leavesPerPage {
		return nil, 0, outline.ErrPage
	}
	out := make([]*Node, 0, leavesPerPage)
	total := 0
	var walk func([]*Node)
	walk = func(nodes []*Node) {
		for _, n := range nodes {
			if len(n.Children) != 0 {
				walk(n.Children)
				continue
			}
			if total/leavesPerPage == page {
				out = append(out, n)
			}
			total++
		}
	}
	walk(nodes)
	if len(out) == 0 {
		return nil, 0, outline.ErrPage
	}
	return out, (total + leavesPerPage - 1) / leavesPerPage, nil
}
