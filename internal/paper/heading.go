// Package paper finds local navigation hints in a single paper's extracted
// text. These are candidate sources, not verified support for a claim.
package paper

import (
	"regexp"
	"strings"
)

var (
	markup   = regexp.MustCompile(`^(?:#{1,6}\s+(.+)|\\(?:part|chapter|(?:sub){0,2}section|paragraph)\*?(?:\[[^]]*\])?\{([^}]+)\}|\\begin\{(abstract)\})`)
	numbered = regexp.MustCompile(`^(?:(?:\d{1,2}(?:\.\d{1,2}){0,4}|[IVX]{1,6}|[A-Z](?:\.\d{1,2}){1,4})\.?\s+|[A-Z]\.\s+|第[零一二三四五六七八九十百0-9]+[章节]\s*|[一二三四五六七八九十]+、\s*)`)
	appendix = regexp.MustCompile(`^(?i:appendi(?:x|ces)\b|附录)`)
	bare     = regexp.MustCompile(`(?i)^(?:abstract|summary|introduction|background|related work|motivation|contributions?|hypotheses|overview|(?:proposed )?(?:methods?|methodology|approach|model|framework|architecture)|experiments?(?: and results)?|experimental (?:setup|results)|(?:main )?results?(?: and discussion)?|evaluation|analysis|ablation stud(?:y|ies)|discussion|limitations?(?: and future work)?|threats to validity|failure cases|future work|conclusions?(?: and future work)?|acknowledg[e]?ments?|references|bibliography|摘要|引言|绪论|背景|相关工作|研究问题|主要贡献|研究方法|方法|模型|模型架构|实验(?:设置|结果|与分析|与结果)?|消融实验|结果(?:与讨论)?|讨论|局限(?:性)?|不足与展望|结论(?:与展望)?|总结|参考文献|致谢)$`)
	roles    = []struct {
		role  string
		match *regexp.Regexp
	}{
		{"limit", regexp.MustCompile(`(?i)\b(?:limitations?|threats to validity|failures?|caveats?|future work|weaknesses|constraints?)\b|局限|限制|不足|失败|展望`)},
		{"evidence", regexp.MustCompile(`(?i)\b(?:experiments?|experimental|results?|evaluation|analysis|ablation|benchmarks?|findings|evidence|comparisons?)\b|实验|结果|评估|评测|消融|验证|对比`)},
		{"method", regexp.MustCompile(`(?i)\b(?:methods?|methodology|approach|models?|architecture|framework|implementation|algorithms?|training|procedure|design)\b|方法|模型|架构|算法|实现|训练|框架`)},
		{"claim", regexp.MustCompile(`(?i)\b(?:abstract|summary|introduction|motivation|contributions?|hypothes[ei]s|research questions?|conclusions?|claims?)\b|摘要|引言|绪论|动机|贡献|研究问题|假设|结论|总结`)},
	}
)

// Heading accepts explicit heading syntax or a short standalone title. Plain
// sentences about an experiment are not sufficient to change the current role.
// Like the source lines, the return value needs redaction before model use.
func Heading(text string) (section, role string) {
	s := strings.TrimSpace(text)
	if s == "" || len(s) > 256 || strings.ContainsAny(s, "\n\t") {
		return "", ""
	}
	m := markup.FindStringSubmatch(s)
	if m != nil {
		s = strings.TrimSpace(strings.TrimRight(m[1]+m[2]+m[3], "#"))
	}
	s = strings.Trim(s, "* :：")
	prefix := numbered.FindString(s)
	if m == nil {
		if prefix == "" && !appendix.MatchString(s) {
			if !bare.MatchString(s) {
				return "", ""
			}
		} else if strings.ContainsAny(s, "。？！;；") || strings.HasSuffix(s, ".") {
			return "", ""
		}
	}
	title := strings.TrimSpace(s[len(prefix):])
	if title == "" || (m == nil && title[0] >= '0' && title[0] <= '9') {
		return "", ""
	}
	for _, r := range roles {
		if r.match.MatchString(title) {
			return s, r.role
		}
	}
	return s, ""
}
