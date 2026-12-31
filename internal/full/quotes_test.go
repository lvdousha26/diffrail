package full

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/provider"
)

func TestMergePreservesLeafEvidenceAfterRestore(t *testing.T) {
	facts := []string{
		"只有管理员可授予临时权限。",
		"解析失败时回退到旧清单。",
		"插件声明变化会触发重载。",
		"移动两个常量的定义。",
	}
	var leaves []*Node
	var keys []string
	for i, fact := range facts {
		key := fmt.Sprintf("%064x", i+1)
		keys = append(keys, key)
		leaves = append(leaves, &Node{key: key, Title: fmt.Sprintf("条目 %d", i), Impact: fact})
	}
	old := New(nil, "zh", 0, &Memo{})
	old.level = []*Node{
		branch("清单", "配置变动", []*Node{
			branch("读取", "校验格式", leaves[:2]),
			branch("更新", "注册插件", leaves[2:]),
		}),
		{key: strings.Repeat("a", 64), Title: "样式", Impact: "布局调整"},
	}
	old.remember()
	data, err := old.memo.Snapshot("")
	if err != nil {
		t.Fatal(err)
	}
	m := &Memo{}
	if err := m.Restore("", data); err != nil {
		t.Fatal(err)
	}
	// An unrelated addition forces an existing two-level subtree to
	// participate in a new merge. Its leaves have no source in the archive.
	j := New(reuseClient(t), "zh", 0, m)
	keys = append(keys, old.level[1].key, "new-a", "new-b", "new-c")
	fresh := planKeys(t, j, keys, 50)
	if j.Reused != 5 || len(j.queue) != 1 {
		t.Fatalf("expected intact cached branches: %+v", j.Progress)
	}
	p, err := j.Step(t.Context(), 0, 0)
	if err != nil || p.Phase != "merge" || len(j.merge) != 5 {
		t.Fatalf("missing merge: %+v %v", p, err)
	}
	evidence := j.merge[0].Evidence
	for _, fact := range facts[:3] {
		if strings.Count(evidence, fact) != 1 {
			t.Errorf("missing or duplicate leaf %q in %q", fact, evidence)
		}
	}
	if !strings.HasPrefix(evidence, "配置变动\n叶摘要") || strings.Contains(evidence, facts[3]) || strings.Contains(evidence, "source text") {
		t.Fatalf("wrong merge evidence: %q", evidence)
	}
	if cost, err := j.client.Estimate(j.lang, j.merge, true); err != nil || p.NextCost != cost {
		t.Fatalf("estimate did not reserve the quotes: %d %v", cost, err)
	}
	before := j.mergeKey
	fresh[0].Impact = "所有账户可授予临时权限。"
	if updated, after := j.mergeInput(); before == after || !strings.Contains(updated[0].Evidence, fresh[0].Impact) {
		t.Fatal("changed quote did not invalidate cached merge")
	}
	fresh[0].Impact = facts[0]
	if done, err := j.Step(t.Context(), p.Cursor, p.Spent+p.NextCost); err != nil || done.Phase != "done" || done.Calls != 2 {
		t.Fatalf("unexpected additional model calls: %+v %v", done, err)
	}
	verifyTree(t, j.Roots(), fresh)
}

func TestLeafQuoteLimitsAndBalancedSelection(t *testing.T) {
	for _, padding := range []int{1, 260} {
		j := New(nil, "en", 0, &Memo{})
		for i := range provider.MaxItems {
			j.level = append(j.level, branch("Overview", "Combined", []*Node{
				{Title: "Rename", Impact: "A constant moved."},
				{Title: "API", Impact: "New endpoint returns JSON."},
				{Title: "Fallback", Impact: "An empty list is returned on failure."},
				{Title: "Policy", Impact: fmt.Sprintf("Permissions %d %s restricted.", i, strings.Repeat("a", padding))},
			}))
		}
		items, _ := j.mergeInput()
		size, count := 0, 0
		for i, item := range items {
			extra := strings.TrimPrefix(item.Evidence, j.level[i].Impact)
			if extra == "" {
				continue
			}
			if !strings.HasPrefix(extra, "\nLeaf · Policy · Permissions") || !strings.HasSuffix(extra, " restricted.") || strings.Count(extra, "\n") != 1 {
				t.Errorf("truncated or unbalanced quotes: %q", extra)
			}
			size += len(extra)
			count++
		}
		if size > maxQuoteBytes || count > maxQuotes || count == 0 {
			t.Fatalf("bad quote limits: %d bytes, %d quotes", size, count)
		}
	}
}
