package full

import (
	"strings"

	"github.com/lvdousha26/diffrail/internal/provider"
)

const (
	maxQuotes     = 6
	maxQuoteBytes = 1536
	maxQuoteLine  = 320
)

// These hints select existing text, never manufacture an assessment. Keep
// each category separate so routine edits cannot crowd out an exception.
var leafHints = [...][]string{
	{"权限", "授权", "鉴权", "认证", "管理员", "访问控制", "permission", "authoriz", "authenticat", "admin", "access control", "privilege", "forbidden", "access denied"},
	{"异常", "失败", "报错", "超时", "回退", "兜底", "拒绝", "仅当", "除非", "为空", "错误", "例外", "缺失", "未知", "exception", "fail", "error", "timeout", "fallback", "reject", "unless", "only if", "missing", "empty", "unknown"},
	{"接口", "路由", "触发", "返回", "重载", "新增", "删除", "启用", "禁用", "api", "endpoint", "route", "trigger", "return", "reload", "enable", "disable", "remove"},
}

// At each merge, look through intermediate summaries to the original
// leaves, including those restored from disk. Never send source text here.
func leafQuotes(node *Node) [len(leafHints)]string {
	var scores [len(leafHints)]int
	var picks [len(leafHints)]string
	visitLeaves(node.Children, func(leaf *Node) {
		if len(leaf.Impact) > maxQuoteLine || strings.Contains(node.Impact, leaf.Impact) {
			return
		}
		text := strings.ToLower(leaf.Title + " " + leaf.Impact)
		for i, words := range leafHints {
			score := 0
			for _, word := range words {
				if strings.Contains(text, word) {
					score++
				}
			}
			if score > scores[i] {
				quote := leaf.Title + " · " + leaf.Impact
				if len(quote) > maxQuoteLine {
					quote = leaf.Impact
				}
				scores[i], picks[i] = score, quote
			}
			if score > 0 {
				break
			}
		}
	})
	return picks
}

// Check every child's permission boundaries before spending space on less
// specific edits. Drop whole sentences to avoid cutting off a negation.
func addLeafQuotes(lang string, items []provider.Item, children []*Node) {
	prefix := "\nLeaf · "
	if lang == "zh" {
		prefix = "\n叶摘要 · "
	}
	quotes := make([][len(leafHints)]string, len(children))
	for i, child := range children {
		quotes[i] = leafQuotes(child)
	}
	remaining, count := maxQuoteBytes, 0
	for category := range leafHints {
		for i, list := range quotes {
			quote := list[category]
			if quote == "" || len(prefix)+len(quote) > remaining {
				continue
			}
			items[i].Evidence += prefix + quote
			remaining -= len(prefix) + len(quote)
			count++
			if count == maxQuotes {
				return
			}
		}
	}
}
