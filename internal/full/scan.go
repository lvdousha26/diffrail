// Package full prepares a complete review locally, then sends a bounded
// group of model requests for each explicit step from the browser.
package full

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/lvdousha26/diffrail/internal/affinity"
	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/paper"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

const (
	batchBytes = 24 << 10
	maxPacked  = 32 << 20
	maxBlocks  = 32768
)

var ErrLimit = errors.New("too many changes for full review")

// Pack the redacted evidence in memory. Never create a spool file containing
// source code. A completed request releases its batch immediately.
type packet struct {
	data   []byte
	retry  []provider.Item
	nodes  []*Node
	cost   int
	failed bool
}

func (p packet) unpack() ([]provider.Item, error) {
	if p.retry != nil {
		return p.retry, nil
	}
	reader := flate.NewReader(bytes.NewReader(p.data))
	defer reader.Close()
	var items []provider.Item
	// A JSON control character takes at most six encoded bytes.
	err := json.NewDecoder(io.LimitReader(reader, 256<<10)).Decode(&items)
	if err != nil || len(items) != len(p.nodes) {
		return nil, errors.New("invalid local batch")
	}
	return items, nil
}

// Only the at-most-three interrupted packets need to retain unpacked input.
// Drop the compressed copy and all accepted rows. IDs are local to a request.
func (p packet) missing(items []provider.Item) packet {
	next := packet{failed: p.failed}
	for i, node := range p.nodes {
		if node.Title == "" {
			item := items[i]
			item.ID = len(next.nodes) + 1
			next.nodes = append(next.nodes, node)
			next.retry = append(next.retry, item)
		}
	}
	return next
}

// Keep relationship hints out of stored labels. Their references are valid
// only in the original TREE, never in a smaller BLOCKS retry.
func treeInput(items []provider.Item, nodes []*Node) []provider.Item {
	remaining := batchBytes
	for _, item := range items {
		remaining -= len(item.Label) + len(item.Evidence)
	}
	hinted := slices.Clone(items)
	outline.AddRelationHints(hinted, signalsOf(nodes), remaining)
	return hinted
}

type scan struct {
	risks                    outline.RiskList
	level                    []*Node
	queue                    []packet
	packed, estimate, reused int
	items                    []provider.Item
	nodes                    []*Node
	size                     int
}

// Risks includes only files that passed the entire scan, even on cache hits.
func (j *Job) Risks() outline.RiskList { return j.risks }

func (s *scan) flush(j *Job) error {
	if len(s.items) == 0 {
		return nil
	}
	var cost int
	var err error
	if j.treeRequest() {
		cost, err = j.client.EstimateTree(j.lang, treeInput(s.items, s.nodes))
		// A paper may fit the leaf prompt but not the extra citations
		// and parent topics. Keep the leaf batch and merge separately.
		if j.paper && errors.Is(err, provider.ErrWindow) {
			j.Strategy = "batch"
		}
	}
	if !j.treeRequest() {
		cost, err = j.client.Estimate(j.lang, s.items, false)
	}
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if j.writer == nil {
		j.writer, err = flate.NewWriter(&buf, flate.BestSpeed)
		if err != nil {
			return err
		}
	} else {
		j.writer.Reset(&buf)
	}
	if err := json.NewEncoder(j.writer).Encode(s.items); err != nil {
		return err
	}
	if err := j.writer.Close(); err != nil {
		return err
	}
	s.packed += buf.Len()
	if s.packed > maxPacked {
		return ErrLimit
	}
	s.estimate += cost
	s.queue = append(s.queue, packet{data: buf.Bytes(), nodes: s.nodes, cost: cost})
	s.nodes, s.items, s.size = nil, nil, 0
	return nil
}

func (s *scan) add(j *Job, block outline.Block) error {
	if len(s.level) >= maxBlocks {
		return ErrLimit
	}
	s.risks.Add(block)
	n := &Node{Detail: block.Detail, scope: block.Scope, key: block.Key}
	if j.paper {
		// A static paper can repeat a passage verbatim. Include its input
		// ordinal so a model-reordered tree reopens the same occurrence.
		key := sha256.Sum256([]byte(strconv.Itoa(len(s.level)) + "\x00" + block.Key))
		n.key = hex.EncodeToString(key[:])
		n.signals = affinity.Figures(paper.FigureIDs(block.Item.Evidence))
	} else {
		n.signals = affinity.Extract(outline.Redact(block.Detail.Path), block.Item.Label, block.Item.Evidence)
	}
	s.level = append(s.level, n)
	// The last completed tree survives churn in the general FIFO cache.
	if r := j.prior.leaves[n.key]; r != nil {
		n.Title, n.Impact = r.title, r.impact
	} else if groups := j.memo.get(n.key); groups != nil {
		n.Title, n.Impact = groups[0].Title, groups[0].Impact
		if j.paper {
			n.setLeafLinks(groups[0])
		}
	}
	if n.Title != "" {
		s.reused++
		return nil
	}
	item := block.Item
	size := len(item.Label) + len(item.Evidence)
	if len(s.items) == provider.MaxItems || s.size+size > batchBytes || j.splitPacket(s.items, item, s.size+size) {
		if err := s.flush(j); err != nil {
			return err
		}
	}
	item.ID = len(s.items) + 1
	s.nodes = append(s.nodes, n)
	s.items = append(s.items, item)
	s.size += size
	return nil
}

// Plan works a few files at a time so a large repository can outlive one
// HTTP request. Calling Plan again after a pause only synchronizes progress.
func (j *Job) Plan(ctx context.Context, repo *review.Repo, mode string, files []review.File) (Progress, error) {
	if j.ready {
		return j.progress("ready"), nil
	}
	start := time.Now()
	walk := outline.WalkBlocks
	if j.paper {
		walk = outline.WalkPaperBlocks
	}
	for j.Scanned < len(files) {
		// The scan is append-only. Commit its new slice lengths only after
		// the entire file passes Git's revision and UTF-8 checks.
		next := j.scan
		err := walk(ctx, repo, mode, files[j.Scanned], func(b outline.Block) error {
			return next.add(j, b)
		})
		switch {
		case errors.Is(err, review.ErrNotText):
			j.Skipped++
		case err != nil:
			return Progress{}, err
		default:
			j.scan = next
			j.Files++
		}
		j.Scanned++
		j.Total = len(j.level)
		j.Covered, j.Reused = j.reused, j.reused
		if j.Scanned < len(files) && time.Since(start) >= 400*time.Millisecond {
			return j.progress("scan"), nil
		}
	}
	// Only a fresh tree that fits in one packet can share a request.
	// Incremental jobs never resend cached leaves to fill out a tree.
	j.Strategy = "batch"
	if len(j.queue) == 0 && len(j.items) > 0 && j.reused == 0 {
		j.Strategy = "tree"
	}
	if err := j.flush(j); err != nil {
		return Progress{}, err
	}
	j.writer = nil
	// Two separately summarized halves can return just two topics each.
	// A paper still needs one merge that sees all four together, unless
	// the whole tree has already been restored or generated in one call.
	j.finalMerge = j.paper && j.Total > 1 && (j.reused < j.Total || len(j.prior.roots) == 0)
	j.reuse()
	// TREE's IDs refer to the original scan order. Only reorder independent
	// leaves for display, or the inputs to a round of multiple merges.
	if len(j.level) > provider.MaxItems || !j.treeRequest() && j.Total <= 4 && j.reused < j.Total {
		j.level = relatedOrder(j.level)
	}
	if err := j.prepare(); err != nil {
		return Progress{}, err
	}
	j.Estimate = j.estimate
	if j.Phase == "done" {
		j.Strategy = "cached"
	} else if j.Strategy == "batch" {
		j.Estimate += j.mergeEstimate()
	}
	j.ready = true
	return j.progress("ready"), nil
}
