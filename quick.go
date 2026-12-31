package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/lvdousha26/diffrail/internal/outline"
	"github.com/lvdousha26/diffrail/internal/provider"
	"github.com/lvdousha26/diffrail/internal/review"
)

// Cache only the model's partition for identical redacted input. Always
// bind it to fresh file handles and ranges. A credential, language or
// comparison change starts a new memo.
type quickMemo struct {
	mu      sync.Mutex
	results map[[32]byte][]provider.Group
	last    *directSnapshot
}

type quickInput struct {
	plan  outline.Plan
	items []provider.Item
	hash  [32]byte
}

func (s *summarySession) quickPlan(ctx context.Context, repo *review.Repo, scope outline.Scope) (quickInput, error) {
	prepare := outline.Prepare
	if s.paper {
		prepare = outline.PreparePaper
	}
	plan, err := prepare(ctx, repo, s.mode, scope)
	if err != nil {
		return quickInput{}, err
	}
	prepareItems := plan.RelatedItems
	if s.paper {
		prepareItems = plan.PaperItems
	}
	items := prepareItems()
	key := sha256.New()
	if err := json.NewEncoder(key).Encode(items); err != nil {
		return quickInput{}, err
	}
	return quickInput{plan, items, [32]byte(key.Sum(nil))}, nil
}

var errStartupDisabled = errors.New("automatic review disabled")

// Store the n sorted leaves followed by their parents in one atomic entry.
// The separate key keeps old one-level partitions readable and prevents
// loading half of a review after eviction, interruption or corruption.
func (s *summarySession) quickResult(ctx context.Context, node *summaryNode, input quickInput, cacheOnly bool) (provider.Result, bool, error) {
	n := len(input.items)
	two := node == s.root && s.twoLevels && n > 1
	key := input.hash
	valid := provider.ValidPartition
	summarize := s.client.Summarize
	if two {
		key = sha256.Sum256(append([]byte("quick-tree/v1:"), key[:]...))
		valid = func(groups []provider.Group, n int) bool {
			if len(groups) == n && s.paper && n <= 4 {
				// A short paper can return its verified leaves alone.
				return provider.ValidLeaves(groups, n)
			}
			return len(groups) > n && provider.ValidTree(groups[n:], groups[:n], n)
		}
		summarize = s.client.SummarizeTree
	}
	if cached := s.partition(key, n, valid); cached != nil {
		result := provider.Result{Groups: cached}
		if two {
			result.Groups, result.Topics = cached[:n], cached[n:]
		}
		return result, true, nil
	}
	if cacheOnly {
		return provider.Result{}, false, nil
	}
	// Only the owner of the root's busy flag can make its first paid call.
	// Recheck after sampling: another viewer may have disabled startup.
	if node == s.root && s.startup {
		if !startupAllowed(s.savedID) {
			return provider.Result{}, false, errStartupDisabled
		}
		s.startup = false
	}
	result, err := summarize(ctx, s.lang, input.items)
	if err == nil {
		groups := result.Groups
		if len(result.Topics) != 0 {
			groups = slices.Concat(groups, result.Topics)
		}
		s.savePartition(ctx, key, groups)
	}
	return result, false, err
}

func (s *summarySession) partition(hash [32]byte, size int, valid func([]provider.Group, int) bool) []provider.Group {
	m := s.quick
	m.mu.Lock()
	cached := m.results[hash]
	m.mu.Unlock()
	if cached != nil {
		return cached
	}
	diskKey := hex.EncodeToString(hash[:])
	if b := s.disk.load(diskKey, 128<<10); b != nil {
		if readJSON(bytes.NewReader(b), &cached) == nil && valid(cached, size) {
			m.put(hash, cached)
			return cached
		}
		s.disk.warning.Store(true)
	}
	return nil
}

func (s *summarySession) savePartition(ctx context.Context, hash [32]byte, groups []provider.Group) {
	s.quick.put(hash, groups)
	if s.disk != nil {
		data, _ := json.Marshal(groups)
		s.disk.save(ctx, hex.EncodeToString(hash[:]), data)
	}
}

func (m *quickMemo) put(hash [32]byte, groups []provider.Group) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.results) >= 1024 {
		for k := range m.results {
			delete(m.results, k)
			break
		}
	}
	m.results[hash] = groups
}

// A sibling may have changed since this node was created. Never mix
// revisions within the requested branch, even across noncontiguous spans.
func (v *view) matchBranch(s *summarySession, node *summaryNode, scope *outline.Scope) bool {
	if node == s.root || s.path != "" {
		return v.matches(s, scope)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, source := range node.sources {
		for _, file := range source.Files {
			if live, ok := v.files[file.Path]; !ok || live.Revision != file.Revision {
				return false
			}
		}
	}
	current, ok := v.liveFiles(scope.Files)
	if ok {
		scope.Files = current
	}
	return ok
}

// Caller holds v.mu. Keep the cached node immutable when refreshing handles.
func (v *view) liveFiles(files []review.File) ([]review.File, bool) {
	current := make([]review.File, len(files))
	for i, file := range files {
		live, ok := v.files[file.Path]
		if !ok || live.Revision != file.Revision {
			return nil, false
		}
		current[i] = live
	}
	return current, true
}
