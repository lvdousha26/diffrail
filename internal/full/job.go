package full

import (
	"compress/flate"
	"context"
	"errors"

	"github.com/lvdousha26/diffrail/internal/provider"
)

type Progress struct {
	Phase    string         `json:"phase"`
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
	client   *provider.Client
	memo     *Memo
	lang     string
	path     string
	prior    history
	writer   *flate.Writer
	ready    bool
	next     []*Node
	merge    []provider.Item
	mergeKey string
}

func New(client *provider.Client, lang string, skipped int, memo *Memo, path ...string) *Job {
	j := &Job{client: client, lang: lang, memo: memo, Progress: Progress{Skipped: skipped}}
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
		j.Phase, j.NextCost = "blocks", j.queue[0].cost
		return nil
	}
	for len(j.level) > 4 {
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
	j.Phase, j.NextCost = "done", 0
	j.remember()
	return nil
}

func (j *Job) account(u *provider.Usage) {
	j.Calls++
	j.Cursor++
	if u == nil {
		j.Unknown++
		j.Spent += j.NextCost
		return
	}
	j.Usage.Total += u.Total
	j.Usage.Prompt += u.Prompt
	j.Usage.Completion += u.Completion
	j.Spent += u.Total
}

// A duplicate cursor can read the latest result but cannot spend again.
// Errors retain the current batch. A retry requires an explicit new step.
func (j *Job) Step(ctx context.Context, cursor, budget int) (Progress, error) {
	if !j.ready || j.Total == 0 || cursor > j.Cursor {
		return Progress{}, ErrNotReady
	}
	if j.Phase == "done" || cursor != j.Cursor {
		return j.Progress, nil
	}
	if budget > 0 && j.NextCost > budget-j.Spent {
		return j.progress("budget"), nil
	}
	if err := ctx.Err(); err != nil {
		return Progress{}, err
	}
	var result provider.Result
	var err error
	var batch packet
	if len(j.queue) > 0 {
		batch = j.queue[0]
		items, unpackErr := batch.unpack()
		if unpackErr != nil {
			return Progress{}, unpackErr
		}
		result, err = j.client.SummarizeBlocks(ctx, j.lang, items)
	} else {
		result, err = j.client.Merge(ctx, j.lang, j.merge)
	}
	j.account(result.Usage)
	j.Failed, j.Error = 0, ""
	if err != nil {
		if ctx.Err() != nil {
			return Progress{}, ctx.Err()
		}
		j.Phase, j.Error, j.Failed = "error", err.Error(), len(batch.nodes)
		return j.Progress, nil
	}
	if len(batch.nodes) > 0 {
		for i, n := range batch.nodes {
			g := result.Groups[i]
			n.Title, n.Impact = g.Title, g.Impact
			j.memo.put(n.key, []provider.Group{g})
		}
		j.Covered += len(batch.nodes)
		j.queue[0] = packet{}
		j.queue = j.queue[1:]
	} else {
		j.memo.put(j.mergeKey, result.Groups)
		j.combine(result.Groups, len(j.merge))
		j.merge, j.mergeKey = nil, ""
	}
	if err := j.prepare(); err != nil {
		return Progress{}, err
	}
	return j.Progress, nil
}
