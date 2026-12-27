package documents

import (
	"bytes"
	"fmt"
	"strings"
)

// fixturePDF is generated from this test and contains no third-party content.
// Physical page 2 is blank. Page 3 is cropped and rotated. Its visible phrase
// occurs at two deliberately different positions; a third is clipped away.
func fixturePDF() []byte {
	return fixturePDFWithInheritedBounds(false)
}

func fixturePDFWithInheritedBounds(inherited bool) []byte {
	return fixturePDFWithBounds(inherited, "20 20 280 280")
}

func fixturePDFWithBounds(inherited bool, crop string) []byte {
	stream := "BT /F1 14 Tf 40 200 Td (stable result 42.75 mg) Tj ET\nBT /F1 14 Tf 40 130 Td (stable result 42.75 mg) Tj ET\nq 20 20 40 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"
	return fixturePDFWithStream(inherited, crop, stream)
}

func fixturePDFWithStream(inherited bool, crop, stream string) []byte {
	imageStream := "q 100 0 0 100 80 80 cm /Im1 Do Q\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << /XObject << /Im1 9 0 R >> >> /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /CropBox [20 20 280 280] /Rotate 90 /Resources << /Font << /F1 6 0 R >> /XObject << /Im1 9 0 R >> >> /Contents 8 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(imageStream), imageStream),
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length 3 >>\nstream\nabc\nendstream",
	}
	objects[4] = strings.Replace(objects[4], "/CropBox [20 20 280 280]", "/CropBox ["+crop+"]", 1)
	if inherited {
		objects[1] = strings.Replace(objects[1], "/Type /Pages", "/Type /Pages /MediaBox [0 0 300 300]", 1)
		for _, i := range []int{2, 3, 4} {
			objects[i] = strings.Replace(objects[i], "/MediaBox [0 0 300 300] ", "", 1)
		}
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}
