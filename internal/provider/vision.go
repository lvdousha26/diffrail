package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"image"
	"image/draw"
	"image/png"
	"strings"
)

const (
	figurePrefix          = "data:image/png;base64,"
	MaxFigureContext      = 600
	MaxFigureRequestBytes = 9 << 20
)

// Accept pixels only. Bound the decoded image before allocating it, drop
// metadata and composite transparent pixels onto the white PDF background.
func cleanFigure(dataURL string) (string, error) {
	encoded, ok := strings.CutPrefix(dataURL, figurePrefix)
	if !ok || len(encoded) > MaxFigureRequestBytes {
		return "", errInput
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", errInput
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || max(cfg.Width, cfg.Height) > 1280 {
		return "", errInput
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return "", errInput
	}
	dst := image.NewRGBA(img.Bounds())
	draw.Draw(dst, dst.Rect, image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Rect, img, image.Point{}, draw.Over)
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if encoder.Encode(&out, dst) != nil {
		return "", errInput
	}
	return figurePrefix + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}

// A prepared crop is short-lived. The cache stores its digest and answer only.
type Figure struct {
	client *Client
	body   []byte
}

func (f Figure) Key() string {
	sum := sha256.Sum256(f.body)
	return "figure-v1-" + hex.EncodeToString(sum[:])
}

// Use a value receiver to keep the original text model on the session.
func (c Client) PrepareFigure(lang, model, dataURL, caption string) (Figure, error) {
	if model = strings.TrimSpace(model); model != "" {
		c.model = model
	}
	if lang != "zh" && lang != "en" || !validModel(c.model) || c.containsKey(c.model) ||
		caption != "" && (!shortLine(caption, MaxFigureContext) || c.containsKey(caption)) {
		return Figure{}, errInput
	}
	crop, err := cleanFigure(dataURL)
	if err != nil {
		return Figure{}, err
	}
	system := "FIGURE. " + inputRules(lang) + localize(lang)(
		"用简体中文 1–3 句解读所选图表。说明比较对象、清晰可见的数值和单位、支持的结论与限制。图注仅供参考。看不清的值不要猜测。仅返回单行 JSON ",
		"Explain this crop in 1–3 English sentences. Identify comparisons, legible values and units, what the evidence supports and its limits. Use captions only as context. Never guess unreadable values. Return one line of JSON ") +
		`{"answer":"..."}`
	var parts []map[string]any
	if caption != "" {
		parts = append(parts, map[string]any{"type": "text", "text": caption})
	}
	parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": crop}})
	body, err := c.chatPayload(system, parts, 512)
	if err != nil {
		return Figure{}, errInput
	}
	return Figure{client: &c, body: body}, nil
}

func (c *Client) ValidFigureAnswer(answer string) bool {
	return c.validSingleAnswer(answer)
}

func (c *Client) validSingleAnswer(answer string) bool {
	return shortLine(answer, maxAnswerRunes) && !c.containsKey(answer) && !strings.Contains(answer, "data:image/")
}

func (f Figure) Read(ctx context.Context) (Answer, error) {
	if f.client == nil {
		return Answer{}, errInput
	}
	return f.client.singleAnswer(ctx, f.body)
}

// Figures and selections both return one plain-text answer without citations.
func (c *Client) singleAnswer(ctx context.Context, body []byte) (Answer, error) {
	if err := ctx.Err(); err != nil {
		return Answer{}, err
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
	var answer string
	if !decodeContent(summaryJSON(text), map[string]any{"answer": &answer}) {
		return result, errResponse
	}
	answer = strings.Trim(answer, " ")
	if !c.validSingleAnswer(answer) {
		return result, errResponse
	}
	result.Answer = answer
	return result, nil
}
