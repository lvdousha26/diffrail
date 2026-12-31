package provider

import "context"

const (
	MaxExplainText    = 256
	MaxExplainContext = 768
)

// Explain sends just the selection and its optional, redacted local context.
func (c *Client) Explain(ctx context.Context, lang, text, excerpt string) (Answer, error) {
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	if lang != "zh" && lang != "en" || !shortLine(text, MaxExplainText) || c.containsKey(text) ||
		excerpt != "" && (!shortLine(excerpt, MaxExplainContext) || c.containsKey(excerpt)) {
		return Answer{}, errInput
	}
	system := "EXPLAIN. " + inputRules(lang) + localize(lang)(
		"用简体中文 1–3 句解释选中的 text 在 context 中是什么意思、起什么作用。紧扣原文，不猜测，不泛讲背景。仅返回单行 JSON ",
		"Explain what the selected text means and what role it plays in the supplied context in 1–3 plain English sentences. Stay specific. Avoid speculation and generic background. Return only one line of JSON ") +
		`{"answer":"..."}`
	prompt, err := makeMessages(system, map[string]string{"text": text, "context": excerpt}, 8<<10)
	if err != nil {
		return Answer{}, errInput
	}
	body, err := c.chatBody(prompt, 256)
	if err != nil {
		return Answer{}, errInput
	}
	return c.singleAnswer(ctx, body)
}
