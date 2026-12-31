package document

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

var (
	ErrPreviewUnavailable = errors.New("PDF preview requires pdftocairo or pdftoppm (Poppler) on PATH")
	ErrPage               = errors.New("Invalid PDF page or line.")
	renderSlots           = make(chan struct{}, 2)
)

// PDFBox links an extracted source line to the top-left normalized coordinates
// of its text on the original page, independent of preview zoom and resolution.
type PDFBox struct {
	Line int     `json:"line"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
}

type PDFPage struct {
	Page  int      `json:"page"`
	Pages int      `json:"pages"`
	Image string   `json:"image"`
	Boxes []PDFBox `json:"boxes"`
}

const pagePixels = 1600

// RenderPage accepts only a previously imported PDF. Both utilities read
// stdin and write stdout. Never resolve a user-supplied filename on disk.
func RenderPage(ctx context.Context, data []byte, page, pages int, lines map[int]string) (*PDFPage, error) {
	if page < 1 || page > pages || len(data) == 0 || len(data) > MaxBytes {
		return nil, ErrPage
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	select {
	case renderSlots <- struct{}{}:
		defer func() { <-renderSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	n := strconv.Itoa(page)
	args := []string{"-f", n, "-l", n, "-cropbox", "-scale-to", strconv.Itoa(pagePixels), "-png", "-singlefile", "-"}
	exe := popplerPath("pdftocairo")
	if exe != "" {
		args = append(args, "-")
	} else if exe = popplerPath("pdftoppm"); exe == "" {
		return nil, ErrPreviewUnavailable
	}
	png, err := runPoppler(ctx, exe, data, 10<<20, args...)
	if err != nil {
		return nil, err
	}
	if len(png) < 24 || !strings.HasPrefix(png, "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR") {
		return nil, ErrInvalidPDF
	}
	width := int(binary.BigEndian.Uint32([]byte(png[16:20])))
	height := int(binary.BigEndian.Uint32([]byte(png[20:24])))
	if min(width, height) < 1 || max(width, height) > pagePixels+1 {
		return nil, ErrInvalidPDF
	}
	result := &PDFPage{Page: page, Pages: pages, Boxes: []PDFBox{}, Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(png))}
	// A text extraction failure never hides a successfully rendered page.
	if text := popplerPath("pdftotext"); text != "" && len(lines) > 0 {
		layout, err := runPoppler(ctx, text, data, 2<<20, "-f", n, "-l", n, "-cropbox", "-bbox-layout", "-enc", "UTF-8", "-", "-")
		if err == nil {
			result.Boxes = matchBoxes(layout, lines, width, height)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

type pageLayout struct {
	Width  float64 `xml:"width,attr"`
	Height float64 `xml:"height,attr"`
	Lines  []struct {
		X1    float64  `xml:"xMin,attr"`
		Y1    float64  `xml:"yMin,attr"`
		X2    float64  `xml:"xMax,attr"`
		Y2    float64  `xml:"yMax,attr"`
		Words []string `xml:"word"`
	} `xml:"flow>block>line"`
}

// Text order may differ across columns. Only link exact, unambiguous lines
// on the same physical page. Repeated headers or uncertain geometry are
// better served by the page image alone.
func matchBoxes(layout string, lines map[int]string, width, height int) []PDFBox {
	boxes := []PDFBox{}
	var doc struct {
		Pages []pageLayout `xml:"body>doc>page"`
	}
	if err := xml.NewDecoder(strings.NewReader(layout)).Decode(&doc); err != nil || len(doc.Pages) != 1 {
		return boxes
	}
	p := doc.Pages[0]
	if !(p.Width > 0 && p.Height > 0 && math.Abs(p.Width*float64(height)-p.Height*float64(width)) <= p.Width+p.Height) {
		return boxes
	}
	unique := make(map[string]int, len(lines))
	normalize := func(text string) string { return strings.Join(strings.Fields(text), "") }
	for line, text := range lines {
		key := normalize(text)
		if _, seen := unique[key]; seen {
			unique[key] = 0
		} else if key != "" {
			unique[key] = line
		}
	}
	counts := make(map[int]int)
	for _, row := range p.Lines {
		line := unique[normalize(strings.Join(row.Words, ""))]
		if line == 0 {
			continue
		}
		counts[line]++
		if row.X1 >= 0 && row.X2 > row.X1 && row.X2 <= p.Width && row.Y1 >= 0 && row.Y2 > row.Y1 && row.Y2 <= p.Height {
			boxes = append(boxes, PDFBox{Line: line, X: row.X1 / p.Width, Y: row.Y1 / p.Height, W: (row.X2 - row.X1) / p.Width, H: (row.Y2 - row.Y1) / p.Height})
		}
	}
	dst := boxes[:0]
	for _, box := range boxes {
		if counts[box.Line] == 1 {
			dst = append(dst, box)
		}
	}
	return dst
}
