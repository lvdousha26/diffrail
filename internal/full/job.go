package full

import (
	"compress/flate"
	"context"
	"errors"
	"sync"

	"github.com/lvdousha26/diffrail/internal/provider"
)

type Progress struct {
	Phase    string         `json:"phase"`
	Strategy string         `json:"strategy,omitempty"`
	Cursor   int            `json:"cursor"`
	Scanned  int            `json:"scanned"`
	Files    int            `json:"files"`
	Skipped  int            `json:"skipped"`
	Total    int            `json:"total"`
	Covered  int            `json:"covered"`
	Reused   int            `json:"reused"`
	Failed   int            `json:"failed"`
	Estimate int            `json:"estimate"`
	NextCost int            `json:"nextCost"`
	Spent    int            `json:"spent"`
	Calls    int            `json:"calls"`
	Unknown  int            `json:"unknown"`
	Usage    provider.Usage `json:"usage"`
	Error    string         `json:"error,omitempty"`
}

var ErrNotReady = errors.New("full review is not ready")

// Job has a single owner. The HTTP session serializes Plan and Step.
type Job struct {
	Progress
	scan
	ContextTokens int
	client        *provider.Client
	paper         bool
	finalMerge    bool
	memo          *Memo
	lang          string
	path          string
	prior         history
	writer        *flate.Writer
	ready         bool
	next          []*Node
	merge         []provider.Item
	mergeKey      string
}

func New(client *provider.Client, lang string, skipped int, memo *Memo, path ...string) *Job {
	j := &Job{client: client, lang: lang, memo: memo, Progress: Progress{Skipped: skipped}}
	j.paper = client != nil && client.Paper()
	if len(path) != 0 {
		j.path = path[0]
	}
	j.prior = memo.previous(j.path)
	return j
}

func (j *Job) progress(phase string) Progress {
	p := j.Progress
	p.Phase = phase
	return p
}

func (j *Job) Roots() []*Node {
	if j.Phase != "done" {
		return nil
	}
	return j.level
}

// Advance through cached work without making a model request. In particular,
// recomputing an unchanged snapshot should give an estimate of zero.
func (j *Job) prepare() error {
	if len(j.queue) > 0 {
		// A narrowed packet must reserve only its remaining evidence.
		for i := range min(maxParallel, len(j.queue)) {
			p := &j.queue[i]
			if p.cost == 0 {
				cost, err := j.client.Estimate(j.lang, p.retry, false)
				if err != nil {
					return err
				}
				p.cost = cost
			}
		}
		j.Phase, j.NextCost = "blocks", j.queue[0].cost
		return nil
	}
	for len(j.level) > 4 || j.finalMerge && j.Strategy == "batch" {
		items, key := j.mergeInput()
		if groups := j.memo.get(key); groups != nil {
			j.combine(groups, len(items))
			continue
		}
		cost, err := j.client.Estimate(j.lang, items, true)
		if err != nil {
			return err
		}
		j.merge, j.mergeKey = items, key
		j.Phase, j.NextCost = "merge", cost
		return nil
	}
	j.Phase, j.NextCost, j.Error = "done", 0, ""
	j.remember()
	return nil
}

// Account records one attempted call, including malformed or failed replies.
func (j *Progress) Account(u *provider.Usage, cost int) {
	j.Calls++
	j.Cursor++
	if u == nil {
		j.Unknown++
		j.Spent += cost
		return
	}
	j.Usage.Total += u.Total
	j.Usage.Prompt += u.Prompt
	j.Usage.Completion += u.Completion
	j.Spent += u.Total
}

// Even a short paper may need a claim and a table in separate sections
// to cite each other. Ask for parent links in the same leaf request.
func (j *Job) treeRequest() bool {
	return j.Strategy == "tree" && (j.Total > 4 || j.paper && j.Total > 1)
}

const maxParallel = 3

// Reserve the estimate of each packet before launching any requests. The
// browser can still afford one packet even if it can't pay for all three.
func (j *Job) summarize(ctx context.Context, budget int) error {
	type call struct {
		items  []provider.Item
		result provider.Result
		err    error
	}
	var calls []call
	remaining := budget - j.Spent
	for _, p := range j.queue[:min(maxParallel, len(j.queue))] {
		if p.cost <= 0 {
			return ErrNotReady
		}
		if budget > 0 && p.cost > remaining {
			break
		}
		remaining -= p.cost
		items, err := p.unpack()
		if err != nil {
			return err
		}
		calls = append(calls, call{items: items})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			c := &calls[i]
			if j.treeRequest() {
				c.result, c.err = j.client.SummarizeTree(ctx, j.lang, treeInput(c.items, j.queue[i].nodes))
			} else {
				c.result, c.err = j.client.SummarizeBlocks(ctx, j.lang, c.items)
			}
		})
	}
	wg.Wait()

	// Only this goroutine commits, in scan order. Even on cancellation or
	// partial failure, keep every successful response and retry only gaps.
	var retry []packet
	for i, c := range calls {
		p := j.queue[i]
		j.Account(c.result.Usage, p.cost)
		groups := c.result.Groups
		if c.err != nil {
			groups = c.result.Partial
			if ctx.Err() == nil && j.Error == "" {
				j.Error = c.err.Error()
			}
			// A partial TREE can no longer request parents by resending
			// source. Finish missing leaves, then merge summaries only.
			if len(groups) > 0 {
				j.Strategy = "batch"
			}
		}
		for _, g := range groups {
			n := p.nodes[g.IDs[0]-1]
			n.Title, n.Impact = g.Title, g.Impact
			if j.paper {
				n.setLeafLinks(g)
			}
			j.memo.put(n.key, []provider.Group{g})
		}
		j.Covered += len(groups)
		if p.failed {
			j.Failed -= len(groups)
		}
		if len(groups) < len(p.nodes) {
			if len(groups) > 0 {
				p = p.missing(c.items)
			}
			if !p.failed && ctx.Err() == nil {
				j.Failed += len(p.nodes)
				p.failed = true
			}
			retry = append(retry, p)
			continue
		}
		if len(c.result.Topics) != 0 {
			// TREE saw raw evidence. Only reuse its parents via the
			// complete recipe, never under a summaries-only MERGE key.
			j.combine(c.result.Topics, len(p.nodes))
		}
	}
	clear(j.queue[:len(calls)])
	j.queue = j.queue[len(calls)-len(retry):]
	copy(j.queue, retry)
	return nil
}

// A duplicate cursor can read the latest result but cannot spend again.
// Errors retain the failed batches. A retry requires an explicit new step.
func (j *Job) Step(ctx context.Context, cursor, budget int) (Progress, error) {
	if !j.ready || j.Total == 0 || cursor > j.Cursor {
		return Progress{}, ErrNotReady
	}
	if j.Phase == "done" || cursor != j.Cursor || j.Phase == "error" && j.NextCost == 0 {
		return j.Progress, nil
	}
	if budget > 0 && j.NextCost > budget-j.Spent {
		return j.progress("budget"), nil
	}
	if err := ctx.Err(); err != nil {
		return Progress{}, err
	}
	j.Error = ""
	if len(j.queue) > 0 {
		if err := j.summarize(ctx, budget); err != nil {
			return Progress{}, err
		}
	} else {
		result, err := j.client.Merge(ctx, j.lang, j.merge)
		j.Account(result.Usage, j.NextCost)
		if err != nil {
			if ctx.Err() != nil {
				return Progress{}, ctx.Err()
			}
			j.Phase, j.Error = "error", err.Error()
			return j.Progress, nil
		}
		j.memo.put(j.mergeKey, result.Groups)
		j.combine(result.Groups, len(j.merge))
		j.merge, j.mergeKey = nil, ""
	}
	if err := j.prepare(); err != nil {
		// The last response was billable even when its long summaries
		// cannot fit the next merge. Do not send or charge a phantom retry.
		if errors.Is(err, provider.ErrWindow) {
			j.Phase, j.Error, j.NextCost = "error", err.Error(), 0
			return j.Progress, nil
		}
		return Progress{}, err
	}
	if j.Error != "" {
		j.Phase = "error"
	}
	if err := ctx.Err(); err != nil {
		return Progress{}, err
	}
	return j.Progress, nil
}
