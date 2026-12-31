// Package affinity finds inexpensive local links between visible excerpts.
// Links are suggestions for batching, never a partition or a source of IDs.
package affinity

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// Higher values take precedence both when batching and when hinting.
type relation uint8

const (
	figure relation = iota + 1
	feature
	route
	tests
	imports
	calls

	maxSignals = 16
	maxPeers   = 8
)

type key struct {
	kind relation
	name string
}

type signal struct {
	key
	source bool // caller, importer, or test
}

// Signals is an opaque, bounded set. Its zero value represents no evidence.
type Signals struct{ items []signal }

// Figures links excerpts citing the same figure or table. Keep the label
// local and release any backing text retained by a LaTeX regexp capture.
func Figures(keys []string) Signals {
	var x extractor
	for _, id := range keys {
		x.add(figure, id, false)
	}
	return x.Signals
}

// Union interleaves children so one busy block cannot displace all siblings.
func Union(parts []Signals) Signals {
	var out Signals
	for i := range maxSignals {
		more := false
		for _, p := range parts {
			if i < len(p.items) {
				more = true
				v := p.items[i]
				if !slices.Contains(out.items, v) {
					out.items = append(out.items, v)
				}
				if len(out.items) == maxSignals {
					return out
				}
			}
		}
		if !more {
			break
		}
	}
	return out
}

type occurrence struct {
	index  int
	source bool
}

type edge struct {
	peer int
	kind relation
	out  bool
}

func links(items []Signals) [][]edge {
	// A nil bucket is permanently saturated. Pairwise work is bounded even
	// for a generated file with thousands of copies of the same identifier.
	index := make(map[key][]occurrence)
	for i, s := range items {
		for _, v := range s.items {
			bucket, ok := index[v.key]
			if ok && (bucket == nil || len(bucket) == maxPeers) {
				index[v.key] = nil
				continue
			}
			index[v.key] = append(bucket, occurrence{i, v.source})
		}
	}
	graph := make([][]edge, len(items))
	for k, bucket := range index {
		if len(bucket) < 2 {
			continue
		}
		directed := k.kind >= tests
		if directed {
			// Do not guess which of several same-named methods was called.
			// An explicit import can still independently identify the file.
			targets := 0
			for _, entry := range bucket {
				if !entry.source {
					targets++
				}
			}
			if targets != 1 {
				continue
			}
		}
		for i, a := range bucket {
			for _, b := range bucket[i+1:] {
				if a.index == b.index || directed && a.source == b.source {
					continue
				}
				out := !directed || a.source
				graph[a.index] = append(graph[a.index], edge{b.index, k.kind, out})
				graph[b.index] = append(graph[b.index], edge{a.index, k.kind, !out})
			}
		}
	}
	for _, peers := range graph {
		slices.SortFunc(peers, func(a, b edge) int {
			if a.kind != b.kind {
				return cmp.Compare(b.kind, a.kind)
			}
			if a.peer == b.peer && a.out != b.out {
				// Mutual calls can arrive in either map iteration order.
				if a.out {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.peer, b.peer)
		})
	}
	return graph
}

// Order returns a complete zero-based permutation. Start with the strongest
// links, visit related changes together, then retain the order of isolates.
func Order(items []Signals) []int {
	graph := links(items)
	seen := make([]bool, len(items))
	order := make([]int, 0, len(items))
	for strength := calls; strength > 0; strength-- {
		for i, peers := range graph {
			if seen[i] || len(peers) == 0 || peers[0].kind != strength {
				continue
			}
			start := len(order)
			seen[i] = true
			order = append(order, i)
			for at := start; at < len(order); at++ {
				for _, e := range graph[order[at]] {
					if !seen[e.peer] {
						seen[e.peer] = true
						order = append(order, e.peer)
					}
				}
			}
		}
	}
	for i, visited := range seen {
		if !visited {
			order = append(order, i)
		}
	}
	return order
}

// Hints describes up to two outgoing links per item in a model batch.
// Only one-based positions and a fixed vocabulary leave this package.
func Hints(items []Signals) []string {
	out := make([]string, len(items))
	verbs := [...]string{figure: "figure", feature: "feature", route: "route", tests: "tests", imports: "imports", calls: "calls"}
	seen := make([]int, len(items))
	for i, peers := range links(items) {
		var hints []string
		for _, e := range peers {
			if seen[e.peer] == i+1 {
				continue
			}
			seen[e.peer] = i + 1
			if e.out {
				hints = append(hints, verbs[e.kind]+" #"+strconv.Itoa(e.peer+1))
				if len(hints) == 2 {
					break
				}
			}
		}
		out[i] = strings.Join(hints, ", ")
	}
	return out
}
