package provider

import (
	"context"
	"errors"
)

var ErrWindow = errors.New("A block or summary exceeds this model context. Choose a larger context or a smaller input.")

// Changing the scope or strategy must not mutate an in-flight client.
func (c Client) WithWindow(tokens int) *Client {
	c.window = tokens
	return &c
}

func (p messages) inputTokens() int {
	return 20 + textTokens(p.system) + textTokens(p.user)
}

// SmartEstimate uses the same redacted JSON and system message as Smart.
// Allow room for the complete response (including all navigation IDs) when
// checking context, but budget for the expected, shorter response.
func (c *Client) SmartEstimate(lang string, items []Item) (int, bool) {
	prompt, err := c.prepare(smart, lang, items)
	if err != nil {
		return 0, false
	}
	return prompt.inputTokens() + 90*min(4, len(items)) + 4*len(items) + c.linkEstimate(smart, len(items)), true
}

func (c *Client) Smart(ctx context.Context, lang string, items []Item) (Result, error) {
	return c.send(ctx, smart, lang, items)
}

func ValidSmart(groups []Group, n int) bool {
	return smart.validGroups(groups, n)
}
