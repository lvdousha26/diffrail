package document

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"strings"
)

func docx(ctx context.Context, data []byte) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", ErrInvalidDOCX
	}
	// No filesystem extraction, media decompression or relationship lookup.
	parts := make(map[string]*zip.File)
	remaining := uint64(MaxBytes)
	for _, f := range z.File {
		if f.Name != "word/document.xml" && f.Name != "word/styles.xml" {
			continue
		}
		if parts[f.Name] != nil || !f.Mode().IsRegular() {
			return "", ErrInvalidDOCX
		}
		if f.UncompressedSize64 > remaining {
			return "", ErrTooLarge
		}
		remaining -= f.UncompressedSize64
		parts[f.Name] = f
	}
	body := parts["word/document.xml"]
	if body == nil {
		return "", ErrInvalidDOCX
	}
	styles := make(map[string]int)
	if f := parts["word/styles.xml"]; f != nil {
		if err := readStyles(ctx, f, styles); err != nil {
			return "", err
		}
	}
	return readBody(ctx, body, styles)
}

// Walk the WordprocessingML namespace of this part, ignoring other namespaces
// (drawings, alternate representations) and superseded revision content.
func wordXML(ctx context.Context, f *zip.File, root string, visit func(xml.Token) error) error {
	r, err := f.Open()
	if err != nil {
		return ErrInvalidDOCX
	}
	defer r.Close()
	stream := &io.LimitedReader{R: r, N: int64(f.UncompressedSize64) + 1}
	d := xml.NewDecoder(stream)
	var namespace string
	var seen bool
	depth, skip := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := d.Token()
		if err == io.EOF && seen && depth == 0 && stream.N == 1 {
			return nil
		}
		if err != nil || stream.N == 0 {
			return ErrInvalidDOCX
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 128 {
				return ErrInvalidDOCX
			}
			if depth == 1 {
				if seen || t.Name.Local != root {
					return ErrInvalidDOCX
				}
				seen, namespace = true, t.Name.Space
			}
			if skip == 0 && (t.Name.Space != namespace || t.Name.Local == "del" ||
				t.Name.Local == "moveFrom" || t.Name.Local == "pPrChange" || t.Name.Local == "tabs") {
				skip = depth
			}
		case xml.EndElement:
			depth--
			if skip > depth {
				skip = 0
				continue
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(bytes.TrimPrefix(t, []byte("\ufeff")))) != 0 {
				return ErrInvalidDOCX
			}
		case xml.Directive:
			return ErrInvalidDOCX
		default:
			continue
		}
		if skip == 0 {
			if err := visit(token); err != nil {
				return err
			}
		}
	}
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name && (a.Name.Space == e.Name.Space || a.Name.Space == "") {
			return a.Value
		}
	}
	return ""
}

// Word uses outline levels 0..8 for headings and 9 for body text.
func outlineLevel(value string) int {
	if len(value) == 1 && value[0] >= '0' && value[0] <= '8' {
		return min(6, int(value[0]-'0')+1)
	}
	return 0
}

func heading(name string) int {
	name = strings.ToLower(strings.ReplaceAll(name, " ", ""))
	if name == "title" || name == "标题" {
		return 1
	}
	for _, prefix := range []string{"heading", "标题"} {
		if n, ok := strings.CutPrefix(name, prefix); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
			return min(6, int(n[0]-'0'))
		}
	}
	return 0
}

// A style ID can be opaque, especially in localized Word documents.
func readStyles(ctx context.Context, file *zip.File, styles map[string]int) error {
	var id string
	var level int
	return wordXML(ctx, file, "styles", func(token xml.Token) error {
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "style":
				id = attr(t, "styleId")
				level = heading(id)
			case "name":
				level = max(level, heading(attr(t, "val")))
			case "outlineLvl":
				level = outlineLevel(attr(t, "val"))
			}
		case xml.EndElement:
			if t.Name.Local == "style" && id != "" {
				styles[id] = level
				id = ""
			}
		}
		return nil
	})
}

func readBody(ctx context.Context, file *zip.File, styles map[string]int) (string, error) {
	var out strings.Builder
	var seen, body, paragraph, text bool
	var sep byte
	var level int
	err := wordXML(ctx, file, "document", func(token xml.Token) error {
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name.Local == "body" {
				if seen {
					return ErrInvalidDOCX
				}
				seen, body = true, true
			}
			if !body {
				return nil
			}
			if t.Name.Local == "p" {
				if paragraph {
					return ErrInvalidDOCX
				}
				if sep != 0 {
					out.WriteByte(sep)
				}
				sep = '\n'
				paragraph, level = true, 0
			}
			if !paragraph {
				return nil
			}
			switch t.Name.Local {
			case "pStyle":
				id := attr(t, "val")
				var ok bool
				if level, ok = styles[id]; !ok {
					level = heading(id)
				}
			case "outlineLvl":
				level = outlineLevel(attr(t, "val"))
			case "t":
				text = true
			case "tab":
				out.WriteByte('\t')
			case "br", "cr":
				out.WriteByte('\n')
			}
		case xml.CharData:
			if text {
				// Insert the heading once, even when Word splits its text
				// across multiple runs. Empty headings stay blank.
				if level != 0 && len(t) != 0 {
					out.WriteString(strings.Repeat("#", level) + " ")
					level = 0
				}
				out.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "body":
				body = false
			case "t":
				text = false
			case "tc":
				sep = '\t'
			case "tr":
				sep = '\n'
			case "p":
				if !paragraph {
					return ErrInvalidDOCX
				}
				paragraph = false
			}
		}
		if out.Len() > MaxBytes {
			return ErrTooLarge
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if !seen {
		return "", ErrInvalidDOCX
	}
	return out.String(), nil
}
