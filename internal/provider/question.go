package provider

import (
	"context"
	"strings"
)

// Question carries one topic, at most one previous turn and only the
// redacted excerpts selected for this question. IDs are local to this turn.
type Question struct {
	Title            string `json:"title"`
	Impact           string `json:"impact"`
	Question         string `json:"question"`
	PreviousQuestion string `json:"previousQuestion,omitempty"`
	PreviousAnswer   string `json:"previousAnswer,omitempty"`
	Items            []Item `json:"items"`
}

type Answer struct {
	Answer string `json:"answer"`
	IDs    []int  `json:"ids"`
	Usage  *Usage `json:"usage"`
}

const (
	maxQuestionRunes = 500
	maxAnswerRunes   = 800
	maxQuestionItems = 4
)

func askInstructions(source, lang string) string {
	local := localize(lang)
	var focus string
	switch source {
	case "document", "paper":
		focus = local("区分文档或论文中的主张、证据与局限。", "Distinguish claims, evidence and limitations in this document or paper.")
	case "project":
		focus = local("区分项目实现、注释和测试预期。", "Distinguish project implementation, comments and test expectations.")
	case "compare":
		focus = local("仅对比这两个版本。", "Compare only these two versions.")
	default:
		focus = local("关注 Git 改动的行为和后果。", "Focus on the behavior and consequences of the Git changes.")
	}
	if source == "document" || source == "project" || source == "paper" {
		focus += local(" L 加数字是行号。", " L followed by digits marks a line number.")
	}
	return "ASK. " + local(
		"用自然的简体中文，针对 question 直接回答 1–3 句。仅以本次 items 为依据，主题和上轮问答只用来理解问题。",
		"Answer question directly in 1–3 plain English sentences. Use only current items as evidence. The topic and previous turn only clarify intent. ") +
		focus + sourceNotation(source, lang, true) + "\n" + inputRules(lang) + local(
		"answer 用单行纯文本，不写路径、行号或链接。ids 仅列本轮有依据的整数 ID，不重复，无相关依据时用 []。仅返回 JSON ",
		"Use one line of plain text without paths, line numbers or links. Cite only distinct integer IDs from current supporting items, or [] if none. Return only JSON ") +
		`{"answer":"...","ids":[1]}`
}

func (c *Client) questionBody(lang string, q Question) ([]byte, error) {
	if !ValidText(q.Title, q.Impact) || !shortLine(q.Question, maxQuestionRunes) ||
		len(q.Items) > maxQuestionItems || !validItems(lang, q.Items) {
		return nil, errInput
	}
	if q.PreviousQuestion != "" || q.PreviousAnswer != "" {
		if !shortLine(q.PreviousQuestion, maxQuestionRunes) || !shortLine(q.PreviousAnswer, maxAnswerRunes) {
			return nil, errInput
		}
	}
	for _, text := range []string{q.Title, q.Impact, q.Question, q.PreviousQuestion, q.PreviousAnswer} {
		if c.containsKey(text) {
			return nil, errInput
		}
	}
	size := 0
	for _, item := range q.Items {
		size += len(item.Label) + len(item.Evidence)
		if size > 8<<10 || c.containsKey(item.Label) || c.containsKey(item.Evidence) {
			return nil, errInput
		}
	}
	prompt, err := makeMessages(askInstructions(c.source, lang), q, 16<<10)
	if err != nil {
		return nil, err
	}
	return c.chatBody(prompt, 512)
}

// Ask makes one request. Only IDs from the supplied evidence can become
// citations. Retain provider-reported usage even if the answer is rejected.
func (c *Client) Ask(ctx context.Context, lang string, q Question) (Answer, error) {
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	body, err := c.questionBody(lang, q)
	if err != nil {
		return Answer{}, errInput
	}
	data, err := c.post(ctx, body)
	if err != nil {
		return Answer{Usage: failedUsage(data)}, err
	}
	text, usage, err := decodeEnvelope(data)
	result := Answer{Usage: usage}
	if err != nil {
		return result, err
	}
	var reply string
	var ids []int
	if !decodeContent(text, map[string]any{"answer": &reply, "ids": &ids}) || ids == nil || len(ids) > len(q.Items) {
		return result, errResponse
	}
	reply = strings.Trim(reply, " ")
	if !shortLine(reply, maxAnswerRunes) || c.containsKey(reply) {
		return result, errResponse
	}
	var seen [maxQuestionItems + 1]bool
	for _, id := range ids {
		if id < 1 || id > len(q.Items) || seen[id] {
			return result, errResponse
		}
		seen[id] = true
	}
	result.Answer, result.IDs = reply, ids
	return result, nil
}
