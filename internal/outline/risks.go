package outline

import (
	"path"
	"regexp"
	"strings"
)

// Risk points to a line worth checking. Neither the line nor the matched
// expression is kept in the list or added to the model input.
type Risk struct {
	Kind     string
	Path     string
	Old, New int
	Scope    Scope
}

type RiskList struct {
	Items []Risk
	Total int
}

const maxRisks = 32768

var nonProduction = regexp.MustCompile(`(?:^|/)(?:tests?|testdata|__tests__|specs?|fixtures?|docs?)/|(?:^|/)(?:tests?|spec)[_.-]|[_.-](?:tests?|spec)\.`)

func riskPath(name string) bool {
	name = strings.ToLower(strings.ReplaceAll(name, `\`, "/"))
	switch path.Ext(name) {
	case ".md", ".mdx", ".markdown", ".txt", ".rst", ".adoc", ".tex", ".docx", ".pdf":
		return false
	}
	return name != "" && !nonProduction.MatchString(name)
}

// Each alternative must contain at least one of the listed fragments.
// Reject ordinary edits with cheap substring searches before running regexps.
type riskRule struct {
	kind      string
	added     bool
	fragments []string
	pattern   *regexp.Regexp
}

func (rule riskRule) matches(code string) [][]int {
	for _, fragment := range rule.fragments {
		if strings.Contains(code, fragment) {
			return rule.pattern.FindAllStringIndex(code, -1)
		}
	}
	return nil
}

// These are block-local review hints, not data-flow analysis.
var riskRules = []riskRule{
	{"permission", false, []string{"admin", "superuser", "owner", "permission", "role", "access", "authoriz", "can", "allowed"}, regexp.MustCompile(
		`\b(?:(?:is|has|check|require|ensure|assert|verify|must)_?(?:admin|superuser|owner|permission[s]?|role|access|authorized)|` +
			`admin_required|permission_required|authorize|can_?(?:access|edit|delete|write|manage)|allowed)\b(?:\s*\([^)]*\))?|` +
			`\brole\s*(?:[!=]==?|is)\s*["'](?:admin|owner|root)["']`)},
	{"authentication", false, []string{"auth", "login", "logged", "signed", "token", "jwt", "session"}, regexp.MustCompile(
		`\b(?:(?:is|require|check|verify|ensure|assert|must)_?(?:auth|authenticated|login|logged_?in|signed_?in|token|jwt|session)|` +
			`(?:login|auth|jwt)_required|authenticate)\b(?:\s*\([^)]*\))?`)},
	{"validation", false, []string{"valid", "sanitize", "check"}, regexp.MustCompile(
		`\b(?:(?:validate|sanitize|is_?valid)(?:_?(?:input|request|body|data|payload|params|schema|args|email))?|` +
			`check_?(?:input|params|request|schema))\s*\([^)]*\)`)},
	{"destructive", true, []string{"drop", "truncate", "delete"}, regexp.MustCompile(
		`(?:^|;\s*|\b(?:exec(?:context)?|execute|query|raw|sql)\s*\(\s*(?:\w+,\s*)?["'\x60]\s*)` +
			`(?:drop\s+(?:table|database|schema)\s+(?:if\s+exists\s+)?[^\s;()]+|truncate\s+(?:table\s+)?[^\s;()]+|` +
			`alter\s+table\s+\S+\s+drop\s+column\s+[^\s;()]+|delete\s+from\s+[\w.\x60"]+\s*(?:;|["'\x60]\s*\)))|` +
			`\.(?:drop_?table|drop_?column|drop_?database)\s*\([^)]*\)`)},
	{"verification", true, []string{"verif", "csrf", "auth", "hostname"}, regexp.MustCompile(
		`\b(?:(?:insecure_?skip_?verify|skip_?(?:tls_?)?verify|disable_?(?:csrf|auth|verification))["']?\s*[:=]\s*(?:true|1|on)|` +
			`(?:reject_?unauthorized|verify(?:_?(?:ssl|tls|peer))?|ssl_?verify|check_?hostname|csrf_?enabled|auth_?required)["']?\s*[:=]\s*(?:false|0|off))\b`)},
}

var (
	riskTokens       = regexp.MustCompile(`"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\x60[^\x60]*\x60|//.*|#.*|--.*|/\*.*?(?:\*/|$)`)
	guardDeclaration = regexp.MustCompile(`^(?:export\s+)?(?:async\s+)?(?:def|func|function|class|interface|type)\s+`)
)

// Old and new sides have independent comment state inside a block.
func riskCode(line string, comment *bool) string {
	if *comment {
		var closed bool
		_, line, closed = strings.Cut(line, "*/")
		*comment = !closed
	}
	if strings.ContainsAny(line, "\"'`/#-") {
		line = riskTokens.ReplaceAllStringFunc(line, func(token string) string {
			switch token[0] {
			case '"', '\'', '`':
				// Keep simple arguments, quoted configuration keys and SQL.
				// Ignore examples of calls and assignments in string literals.
				if strings.ContainsAny(token, "(:=") {
					return `""`
				}
				return token
			case '/':
				*comment = strings.HasPrefix(token, "/*") && !strings.HasSuffix(token, "*/")
			}
			return " "
		})
	}
	line = strings.ToLower(strings.TrimSpace(line))
	if strings.HasPrefix(line, "*") {
		return ""
	}
	if guardDeclaration.MatchString(line) {
		// A declaration alone isn't a removed check. Keep same-line bodies.
		if strings.HasPrefix(line, "def ") || strings.HasPrefix(line, "async def ") {
			_, line, _ = strings.Cut(line, "):")
		} else {
			_, line, _ = strings.Cut(line, "{")
		}
		line = strings.TrimSpace(line)
	}
	return line
}

// Add consumes WalkBlocks output. Only append after comparing both sides so
// moved guards and unchanged statements cancel one-for-one in this block.
// The caller may discard this copy of the list if the file fails validation.
func (r *RiskList) Add(b Block) {
	if b.riskHunks != nil {
		for _, hunk := range b.riskHunks {
			r.Add(hunk)
		}
		return
	}
	d := b.Detail
	if d.Reading || b.Item.Evidence == "" || !riskPath(d.Path) {
		return
	}
	type signal struct {
		rule  int
		match string
	}
	type candidate struct {
		signal
		offset int
	}
	var candidates []candidate
	kept := make(map[signal]int)
	var counts [2]int
	var comments [2]bool
	ordered := true
	for row := range strings.SplitSeq(b.Item.Evidence, "\n") {
		if len(row) == 0 || row[0] != '-' && row[0] != '+' {
			return
		}
		side := 0
		if row[0] == '+' {
			side = 1
		} else if counts[1] != 0 {
			ordered = false
		}
		offset := counts[side]
		counts[side]++
		code := riskCode(row[1:], &comments[side])
		if code == "" {
			continue
		}
		for i, rule := range riskRules {
			if rule.added && d.New == 0 || !rule.added && d.Old == 0 {
				continue
			}
			for _, at := range rule.matches(code) {
				if !rule.added && at[0] > 0 && strings.IndexByte("\"'`", code[at[0]-1]) >= 0 {
					continue
				}
				match := strings.TrimPrefix(code[at[0]:at[1]], ";")
				signature := strings.Join(strings.Fields(match), "")
				key := signal{i, strings.ReplaceAll(signature, "'", `"`)}
				if rule.added == (side == 1) {
					candidates = append(candidates, candidate{key, offset})
				} else {
					kept[key]++
				}
			}
		}
	}
	lastRule, lastOffset := -1, -1
	for _, c := range candidates {
		if kept[c.signal] != 0 {
			kept[c.signal]--
			continue
		}
		// Compare every match, but link each kind only once per line.
		if lastRule == c.rule && lastOffset == c.offset {
			continue
		}
		lastRule, lastOffset = c.rule, c.offset
		r.Total++
		if len(r.Items) >= maxRisks {
			continue
		}
		rule := riskRules[c.rule]
		pair := ordered && counts[0] == counts[1]
		item := Risk{Kind: rule.kind, Path: d.Path, Scope: b.Scope}
		if !rule.added || pair {
			item.Old = d.Old + c.offset
		}
		if rule.added || pair {
			item.New = d.New + c.offset
		}
		if ordered {
			item.narrow(c.offset, counts[0], counts[1])
		}
		r.Items = append(r.Items, item)
	}
}

// A redacted physical line can encompass multiple records. In that case
// keep its entire bounded source block rather than guess a record index.
func (item *Risk) narrow(offset, deleted, added int) {
	if len(item.Scope.spans) != 1 {
		return
	}
	part := item.Scope.spans[0]
	if part.end-part.start != deleted+added {
		return
	}
	item.Scope.spans = nil
	if item.Old > 0 {
		start := part.start + offset
		item.Scope.spans = []span{{start: start, end: start + 1, lines: [4]int{item.Old, item.Old}}}
	}
	if item.New > 0 {
		start := part.start + deleted + offset
		item.Scope.spans = appendSpan(item.Scope.spans, span{start: start, end: start + 1, lines: [4]int{0, 0, item.New, item.New}})
	}
}
