// Package testdocs supplies in-memory documents to tests without user files.
package testdocs

import (
	"bytes"
	"fmt"
)

// PDF builds three pages, with an intentionally blank middle page. Use plain ASCII
// labels and compute offsets in memory so tests never need a local document.
func PDF(first, last string) []byte {
	return ChartPDF(first, last, 0)
}

// ChartPDF varies a vector bar independently from the text layer.
func ChartPDF(first, last string, width int) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 3 /Kids [3 0 R 4 0 R 5 0 R] /MediaBox [0 0 200 200] /Resources << /Font << /A 6 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R >>",
		"<< /Type /Page /Parent 2 0 R /Contents 8 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	for i, label := range []string{first, last} {
		stream := "BT /A 12 Tf 10 100 Td (" + label + ") Tj ET"
		if i == 0 && width > 0 {
			stream += fmt.Sprintf(" 10 50 %d 20 re f", width)
		}
		objects = append(objects, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	var file, offsets bytes.Buffer
	file.WriteString("%PDF-1.4\n")
	for i, obj := range objects {
		fmt.Fprintf(&offsets, "%010d 00000 n \n", file.Len())
		fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := file.Len()
	fmt.Fprintf(&file, "xref\n0 9\n0000000000 65535 f \n%strailer\n<< /Size 9 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", offsets.String(), xref)
	return file.Bytes()
}
