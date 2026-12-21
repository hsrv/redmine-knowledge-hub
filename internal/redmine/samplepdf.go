package redmine

import (
	"bytes"
	"fmt"
	"strings"
)

// BuildSampleSlidePDF generates a minimal valid multi-page PDF document in memory
// so the embedded PDF.js slide viewer works out-of-the-box in -demo mode without external files.
func BuildSampleSlidePDF(title string, slides []string) []byte {
	if len(slides) == 0 {
		slides = []string{"Slide 1", "Slide 2", "Slide 3"}
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	offsets := []int{0} // object 0 unused
	writeObj := func(id int, body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, body)
	}

	// Object 1: Catalog
	// Object 2: Pages
	// Object 3: Font (Helvetica)
	// For each slide i (0..n-1):
	//   Page object: 4 + i*2
	//   Content object: 5 + i*2
	n := len(slides)
	var kids []string
	for i := 0; i < n; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+i*2))
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	writeObj(3, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	escapePDF := func(s string) string {
		s = strings.ReplaceAll(s, "\\", "\\\\")
		s = strings.ReplaceAll(s, "(", "\\(")
		s = strings.ReplaceAll(s, ")", "\\)")
		return s
	}

	for i, slideText := range slides {
		pageObjID := 4 + i*2
		contentObjID := 5 + i*2
		// 16:9 landscape slide (720 x 405 pt)
		writeObj(pageObjID, fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 720 405] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>",
			contentObjID,
		))

		var stream bytes.Buffer
		// Soft header bar
		stream.WriteString("0.94 0.96 0.99 rg 0 335 720 70 re f\n")
		stream.WriteString("0.24 0.66 1.00 rg 0 333 720 3 re f\n")
		// Title text
		stream.WriteString("0.10 0.14 0.22 rg\n")
		fmt.Fprintf(&stream, "BT /F1 22 Tf 36 360 Td (%s) Tj ET\n", escapePDF(title))
		// Slide number
		stream.WriteString("0.35 0.42 0.52 rg\n")
		fmt.Fprintf(&stream, "BT /F1 12 Tf 620 364 Td (Slide %d / %d) Tj ET\n", i+1, n)
		// Body lines
		stream.WriteString("0.15 0.20 0.28 rg\n")
		lines := strings.Split(slideText, "\n")
		y := 285
		for _, ln := range lines {
			fmt.Fprintf(&stream, "BT /F1 15 Tf 42 %d Td (%s) Tj ET\n", y, escapePDF(ln))
			y -= 28
		}
		// Footer
		stream.WriteString("0.50 0.56 0.65 rg\n")
		stream.WriteString("BT /F1 10 Tf 36 22 Td (Redmine Knowledge Hub - Built-in PDF.js Slide Viewer Demo) Tj ET\n")

		content := stream.String()
		writeObj(contentObjID, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
	}

	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(offsets))
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xrefPos)
	return buf.Bytes()
}
