// Package provider summarizes a bounded selection of diff excerpts with a
// single OpenAI-compatible Chat Completions request. It never reads files.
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
	// MaxItems bounds both the local selection and the provider's ID space.
	MaxItems         = 12
	maxItemBytes     = 32 << 10
	maxInputBytes    = 256 << 10
	maxResponseBytes = 128 << 10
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
}

type Usage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
	Total      int `json:"total"`
}

type Result struct {
	Groups []Group `json:"groups"`
	Usage  *Usage  `json:"usage"`
}

type Client struct {
	endpoint   *url.URL
	model, key string
	http       *http.Client
}

var (
	errEndpoint = errors.New("invalid AI endpoint")
	errInput    = errors.New("invalid summary input")
	errResponse = errors.New("invalid AI response")
	errGroups   = errors.New("invalid summary groups")
)

// New validates the settings without making a request. Cleartext HTTP and
// anonymous requests are limited to explicit loopback destinations.
func New(baseURL, model, key string) (*Client, error) {
	u, local, err := endpoint(strings.TrimSpace(baseURL))
	if err != nil {
		return nil, err
	}
	model = strings.TrimSpace(model)
	if model == "" || len(model) > 256 || !utf8.ValidString(model) || strings.IndexFunc(model, unicode.IsControl) >= 0 {
		return nil, errors.New("invalid AI model")
	}
	if key == "" && !local {
		return nil, errors.New("API key required for remote endpoints")
	}
	if len(key) > 4096 || strings.IndexFunc(key, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return nil, errors.New("invalid API key")
	}
	return &Client{
		endpoint: u, model: model, key: key,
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

func (c *Client) requestBody(lang string, items []Item) ([]byte, error) {
	if (lang != "zh" && lang != "en") || len(items) == 0 || len(items) > MaxItems {
		return nil, errInput
	}
	var seen [MaxItems + 1]bool
	for _, item := range items {
		if item.ID < 1 || item.ID > len(items) || seen[item.ID] ||
			len(item.Label)+len(item.Evidence) > maxItemBytes || strings.TrimSpace(item.Label) == "" ||
			!utf8.ValidString(item.Label) || !utf8.ValidString(item.Evidence) {
			return nil, errInput
		}
		seen[item.ID] = true
	}
	data, err := json.Marshal(map[string][]Item{"items": items})
	if err != nil || len(data) > maxInputBytes {
		return nil, errInput
	}
	body := map[string]any{
		"model": c.model, "stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": instructions(lang, len(items))},
			{"role": "user", "content": string(data)},
		},
		"response_format": map[string]string{"type": "json_object"},
	}
	// Keep vendor-specific parameters off other compatible endpoints.
	switch strings.ToLower(c.endpoint.Hostname()) {
	case "api.openai.com":
		body["max_completion_tokens"] = 2048
	case "api.deepseek.com":
		body["thinking"] = map[string]string{"type": "disabled"}
		fallthrough
	default:
		body["max_tokens"] = 1536
	}
	return json.Marshal(body)
}

// Summarize returns any reported usage even if the model's answer is invalid.
// Transport errors, provider messages and payloads may contain secrets, so
// only local, stable error strings cross this boundary.
func (c *Client) Summarize(ctx context.Context, lang string, items []Item) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	body, err := c.requestBody(lang, items)
	if err != nil {
		return Result{}, errInput
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return Result{}, errEndpoint
	}
	req.GetBody = nil // Never replay a paid request.
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, requestError(ctx, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return Result{}, errors.New("AI provider redirect blocked")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Result{}, errors.New("AI provider rejected the API key")
	case resp.StatusCode == http.StatusTooManyRequests:
		return Result{}, errors.New("AI provider rate limit reached")
	case resp.StatusCode != http.StatusOK:
		return Result{}, errors.New("AI provider rejected the request")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return Result{}, requestError(ctx, err)
	}
	if len(data) > maxResponseBytes {
		return Result{}, errors.New("AI response too large")
	}
	return decodeResponse(data, len(items))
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
