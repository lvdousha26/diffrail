package full

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lvdousha26/diffrail/internal/provider"
)

const MaxSnapshotBytes = 32 << 20

var (
	errSnapshot = errors.New("invalid cached topic tree")
	leafKey     = regexp.MustCompile("^[0-9a-f]{64}$")
)

// HasHistory lets an in-memory update skip disk I/O and prefer the live tree.
func (m *Memo) HasHistory(path string) bool {
	return len(m.previous(path).roots) > 0
}

// Snapshot saves only a completed recipe, never a source, position or path.
// After the root count each preorder line holds a leaf fingerprint or a
// branch width, then title and impact. ValidText excludes tabs and newlines.
// A fourth field is only present on papers with citations.
func (m *Memo) Snapshot(path string) ([]byte, error) {
	roots := m.previous(path).roots
	if len(roots) == 0 {
		return nil, nil
	}
	if len(roots) > 4 {
		return nil, errSnapshot
	}
	data := []byte{'0' + byte(len(roots)), '\n'}
	var write func([]recipe) bool
	write = func(nodes []recipe) bool {
		for _, r := range nodes {
			kind := r.key
			if n := len(r.children); n != 0 {
				kind = strconv.Itoa(n)
			} else if !leafKey.MatchString(kind) {
				return false
			}
			if !provider.ValidText(r.title, r.impact) ||
				len(data)+len(kind)+len(r.title)+len(r.impact)+3 > MaxSnapshotBytes {
				return false
			}
			data = append(data, kind...)
			data = append(data, '\t')
			data = append(data, r.title...)
			data = append(data, '\t')
			data = append(data, r.impact...)
			if len(r.links) != 0 {
				links, err := json.Marshal(r.links)
				if err != nil || len(data)+len(links)+2 > MaxSnapshotBytes {
					return false
				}
				data = append(data, '\t')
				data = append(data, links...)
			}
			data = append(data, '\n')
			if len(r.children) > 0 && !write(r.children) {
				return false
			}
		}
		return true
	}
	if !write(roots) {
		return nil, errSnapshot
	}
	return data, nil
}

// Restore bounds each allocation before descending into untrusted data.
// A repeated key still counts once for every occurrence in the tree.
func (m *Memo) Restore(path string, data []byte) error {
	if len(data) < 2 || len(data) > MaxSnapshotBytes || data[0] < '1' || data[0] > '4' || data[1] != '\n' {
		return errSnapshot
	}
	h := history{leaves: make(map[string]*recipe)}
	rest, count, lastLink := string(data[2:]), 0, 0
	var read func([]recipe, int) bool
	read = func(nodes []recipe, height int) bool {
		for i := range nodes {
			r := &nodes[i]
			line, next, ok := strings.Cut(rest, "\n")
			if !ok {
				return false
			}
			rest = next
			kind, text, _ := strings.Cut(line, "\t")
			r.title, text, _ = strings.Cut(text, "\t")
			impact, raw, linked := strings.Cut(text, "\t")
			r.impact = impact
			if !provider.ValidText(r.title, r.impact) {
				return false
			}
			if linked {
				// Even six fully escaped 96-character notes fit in 4 KiB.
				if len(raw) > 4096 || !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &r.links) != nil ||
					len(r.links) == 0 || len(r.links) > provider.MaxLinks {
					return false
				}
				for _, l := range r.links {
					if !l.Valid(maxBlocks) {
						return false
					}
					lastLink = max(lastLink, l.ID)
				}
			}
			if len(kind) == 1 && kind[0] >= '2' && kind[0] <= '4' {
				if height == maxTreeHeight {
					return false
				}
				r.children = make([]recipe, kind[0]-'0')
				if !read(r.children, height+1) {
					return false
				}
			} else {
				if count == maxBlocks || !leafKey.MatchString(kind) {
					return false
				}
				count++
				r.key = kind
				h.leaves[kind] = r
			}
		}
		return true
	}
	h.roots = make([]recipe, data[0]-'0')
	if !read(h.roots, 0) || rest != "" || lastLink > count {
		return errSnapshot
	}
	m.setHistory(path, h)
	return nil
}
