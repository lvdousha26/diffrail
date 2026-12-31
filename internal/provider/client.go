// Package provider summarizes excerpts and answers questions about them
// with one Chat Completions request per operation. It never reads files.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// Only an explicit whole-input overview uses a larger ID space.
	MaxItems         = 12
	MaxSmartItems    = 256
	maxItemBytes     = 32 << 10
	maxInputBytes    = 256 << 10
	maxResponseBytes = 128 << 10
	longReplyLimit   = 2560
)

type Item struct {
	ID       int    `json:"id"`
	Label    string `json:"label"`
	Evidence string `json:"evidence"`
	Partial  bool   `json:"partial"`
}

type Group struct {
	Title  string `json:"title"`
	Impact string `json:"impact"`
	IDs    []int  `json:"ids"`
	Links  []Link `json:"links,omitempty"`
}

type Usage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
	Total      int `json:"total"`
}

type Result struct {
	Groups []Group `json:"groups"`
	Topics []Group `json:"topics,omitempty"`
	Usage  *Usage  `json:"usage"`
	// Unique leaves (BLOCKS/TREE) or disjoint topic hints (SMART).
	// IDs still refer to the original submitted batch.
	Partial []Group `json:"-"`
}

type Client struct {
	endpoint   *url.URL
	model, key string
	local      bool
	source     string
	window     int
	http       *http.Client
}

// SetSource selects how the model should read the input. Call it once
// after New, before sharing the client with any summary or estimate jobs.
func (c *Client) SetSource(kind string) {
	switch kind {
	case "document", "project", "compare", "paper":
		c.source = kind
	default:
		c.source = "" // Working tree, patches and PRs share Git prompts.
	}
}

func (c *Client) Paper() bool { return c.source == "paper" }

var (
	errEndpoint = errors.New("invalid AI endpoint")
	errInput    = errors.New("invalid summary input")
	errResponse = errors.New("invalid AI response")
	errGroups   = errors.New("invalid summary groups")
)

// IsInputError reports a local validation failure before any provider call.
func IsInputError(err error) bool {
	return errors.Is(err, errInput)
}

func validModel(model string) bool {
	return model != "" && len(model) <= 256 && utf8.ValidString(model) && strings.IndexFunc(model, unicode.IsControl) < 0
}

// New validates the settings without making a request. Cleartext HTTP and
// anonymous requests are limited to explicit loopback destinations.
func New(baseURL, model, key string) (*Client, error) {
	u, local, err := endpoint(strings.TrimSpace(baseURL))
	if err != nil {
		return nil, err
	}
	model = strings.TrimSpace(model)
	if !validModel(model) {
		return nil, errors.New("invalid AI model")
	}
	if key == "" && !local {
		return nil, errors.New("API key required for remote endpoints")
	}
	if len(key) > 4096 || strings.IndexFunc(key, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return nil, errors.New("invalid API key")
	}
	return &Client{
		endpoint: u, model: model, key: key, local: local,
		http: &http.Client{
			Timeout:       35 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func endpoint(raw string) (*url.URL, bool, error) {
	if len(raw) > 2048 || strings.ContainsAny(raw, "?#\\%") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return nil, false, errEndpoint
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, false, errEndpoint
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, false, errEndpoint
		}
	}
	host := strings.ToLower(u.Hostname())
	local := host == "localhost"
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is6() != strings.HasPrefix(u.Host, "[") || (!ip.IsLoopback() && !ip.Unmap().IsGlobalUnicast()) {
			return nil, false, errEndpoint
		}
		local = ip.IsLoopback()
	} else if strings.Contains(u.Host, "[") || !validDNSName(host) {
		return nil, false, errEndpoint
	}
	if u.Scheme == "http" {
		if !local {
			return nil, false, errEndpoint
		}
		if host == "localhost" {
			// Never send code in cleartext to a DNS result.
			port := u.Port()
			u.Host = "127.0.0.1"
			if port != "" {
				u.Host += ":" + port
			}
		}
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return nil, false, errEndpoint
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, "/chat/completions") {
		u.Path += "/chat/completions"
	}
	return u, local, nil
}

func validDNSName(name string) bool {
	if len(name) > 253 {
		return false
	}
	// Numeric hosts must be valid IP literals, never abbreviated addresses.
	hasLetter := false
	for _, part := range strings.Split(name, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, r := range part {
			if r >= 'a' && r <= 'z' {
				hasLetter = true
			} else if (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return hasLetter
}

type messages struct {
	system, user string
}

func validItems(lang string, items []Item) bool {
	return validSelection(lang, items, MaxItems)
}

func validSelection(lang string, items []Item, limit int) bool {
	if (lang != "zh" && lang != "en") || len(items) == 0 || len(items) > limit {
		return false
	}
	var seen [MaxSmartItems + 1]bool
	for _, item := range items {
		if item.ID < 1 || item.ID > len(items) || seen[item.ID] ||
			len(item.Label)+len(item.Evidence) > maxItemBytes || strings.TrimSpace(item.Label) == "" ||
			!utf8.ValidString(item.Label) || !utf8.ValidString(item.Evidence) {
			return false
		}
		seen[item.ID] = true
	}
	return true
}

func (c *Client) prepare(op operation, lang string, items []Item) (messages, error) {
	minInputs := 1
	if op == tree || op == merge && c.Paper() {
		minInputs = 2
	} else if op == merge {
		minInputs = 5
	}
	if len(items) < minInputs || !validSelection(lang, items, op.maxItems()) {
		return messages{}, errInput
	}
	prompt, err := makeMessages(op.instructions(c.source, lang, items), map[string][]Item{"items": items}, maxInputBytes)
	if err == nil && c.window > 0 && prompt.inputTokens()+c.replyLimit(op) > c.window {
		return messages{}, ErrWindow
	}
	return prompt, err
}

func makeMessages(system string, input any, limit int) (messages, error) {
	// This nested JSON becomes the user message, never HTML. Keep common
	// code operators like && and <= intact instead of paying for escapes.
	var data strings.Builder
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(input); err != nil {
		return messages{}, errInput
	}
	user := strings.TrimSuffix(data.String(), "\n")
	if len(user) > limit {
		return messages{}, errInput
	}
	return messages{system, user}, nil
}

// Estimate budgets a full batch locally, using the actual system prompt and
// user JSON before HTTP escaping. Allow for two message wrappers and one
// short JSON entry per possible output group. This is a heuristic, not a
// billing cap. Tokenizers, hidden reasoning and actual output lengths vary.
func (c *Client) Estimate(lang string, items []Item, merging bool) (int, error) {
	if merging {
		return c.estimate(merge, lang, items)
	}
	return c.estimate(blocks, lang, items)
}

// EstimateTree reserves both the leaf summaries and their parent topics.
func (c *Client) EstimateTree(lang string, items []Item) (int, error) {
	return c.estimate(tree, lang, items)
}

func (c *Client) estimate(op operation, lang string, items []Item) (int, error) {
	prompt, err := c.prepare(op, lang, items)
	if err != nil {
		return 0, err
	}
	_, groups, _ := op.bounds(len(items))
	if op == tree {
		_, parents, _ := merge.bounds(len(items))
		groups += parents
	}
	perGroup := 70
	if lang == "zh" {
		perGroup = 90
	}
	return prompt.inputTokens() + groups*perGroup + c.linkEstimate(op, len(items)), nil
}

func textTokens(text string) int {
	// Allow three bytes per token for plain ASCII, two for denser
	// punctuation and UTF-8. Accumulate in sixths to avoid floats.
	units := 0
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if ch == ' ' || ch >= '0' && ch <= '9' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' {
			units += 2
		} else {
			units += 3
		}
	}
	return (units + 5) / 6
}

func (c *Client) requestBody(op operation, lang string, items []Item) ([]byte, error) {
	prompt, err := c.prepare(op, lang, items)
	if err != nil {
		return nil, err
	}
	return c.chatBody(prompt, c.replyLimit(op))
}

func (c *Client) replyLimit(op operation) int {
	if c.Paper() {
		switch op {
		case tree:
			return 3584
		case smart:
			return 3072
		case blocks:
			return 2560
		default:
			return 2048
		}
	}
	if op == tree || op == smart {
		// Reserve room for both levels of a tree or all the overview IDs.
		return longReplyLimit
	}
	if strings.EqualFold(c.endpoint.Hostname(), "api.openai.com") {
		return 2048
	}
	return 1536
}

func (c *Client) chatBody(prompt messages, limit int) ([]byte, error) {
	return c.chatPayload(prompt.system, prompt.user, limit)
}

func (c *Client) chatPayload(system string, user any, limit int) ([]byte, error) {
	body := map[string]any{
		"model": c.model, "stream": false,
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"response_format": map[string]string{"type": "json_object"},
	}
	// Keep vendor-specific parameters off other compatible endpoints.
	switch strings.ToLower(c.endpoint.Hostname()) {
	case "api.openai.com":
		body["max_completion_tokens"] = limit
	case "api.deepseek.com":
		body["thinking"] = map[string]string{"type": "disabled"}
		fallthrough
	default:
		body["max_tokens"] = limit
	}
	return json.Marshal(body)
}

// Summarize returns any reported usage even if the model's answer is invalid.
func (c *Client) Summarize(ctx context.Context, lang string, items []Item) (Result, error) {
	return c.send(ctx, overview, lang, items)
}

// SummarizeBlocks returns one short summary per block, sorted by item ID.
func (c *Client) SummarizeBlocks(ctx context.Context, lang string, items []Item) (Result, error) {
	return c.send(ctx, blocks, lang, items)
}

// SummarizeTree returns block summaries sorted by ID and 2–4 topics in one
// request. Even two excerpts can have distinct goals and supporting details.
func (c *Client) SummarizeTree(ctx context.Context, lang string, items []Item) (Result, error) {
	return c.send(ctx, tree, lang, items)
}

// Merge combines summaries into 2–4 topics of at most four children.
// A final paper merge can link even two summaries from separate batches.
func (c *Client) Merge(ctx context.Context, lang string, items []Item) (Result, error) {
	return c.send(ctx, merge, lang, items)
}

func (c *Client) send(ctx context.Context, op operation, lang string, items []Item) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	body, err := c.requestBody(op, lang, items)
	if err != nil {
		return Result{}, err
	}
	data, err := c.post(ctx, body)
	if err != nil {
		return Result{Usage: failedUsage(data)}, err
	}
	result, err := op.decodeModel(data, len(items), c.Paper())
	// A provider may echo its Authorization header. Reject the entire result
	// before any text can reach a cache, while retaining billable usage.
	if c.key != "" && (c.echoedKey(result.Groups) || c.echoedKey(result.Topics) || c.echoedKey(result.Partial)) {
		return Result{Usage: result.Usage}, errResponse
	}
	return result, err
}

// Transport errors, provider messages and payloads may contain secrets, so
// only local, stable error strings cross this boundary.
func (c *Client) post(ctx context.Context, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, errEndpoint
	}
	req.GetBody = nil // Never replay a paid request.
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, requestError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, errors.New("AI provider redirect blocked")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, requestError(ctx, err)
	}
	if len(data) > maxResponseBytes {
		return nil, errors.New("AI response too large")
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return data, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return data, errors.New("AI provider rejected the API key")
	case http.StatusTooManyRequests:
		return data, errors.New("AI provider rate limit reached")
	default:
		return data, errors.New("AI provider rejected the request")
	}
}

func (c *Client) echoedKey(groups []Group) bool {
	for _, g := range groups {
		if c.containsKey(g.Title) || c.containsKey(g.Impact) {
			return true
		}
		for _, link := range g.Links {
			if c.containsKey(link.Note) {
				return true
			}
		}
	}
	return false
}

func (c *Client) containsKey(text string) bool {
	// Short placeholder keys used on loopback could match common words.
	return c.key != "" && strings.Contains(text, c.key) &&
		(!c.local || len(c.key) >= 8 || text == c.key ||
			strings.Contains(text, "Bearer "+c.key) || strings.Contains(text, "="+c.key) ||
			strings.Contains(text, ": "+c.key))
}

func requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("AI request timed out")
	}
	return errors.New("AI provider unreachable")
}
