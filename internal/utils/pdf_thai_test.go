package utils

import (
	"bytes"
	"testing"
)

func TestPositionThai(t *testing.T) {
	reg := sarabunThaiMarks[""]
	cases := []struct {
		name, in, plain string
		marks           []placedMark
	}{
		{"latin untouched", "Total 1,000.00", "Total 1,000.00", nil},
		{"single tone mark stays inline", "ต่อ", "ต่อ", nil},
		{"tone mark lifted over upper vowel", "ที่", "ที",
			[]placedMark{{r: '่', at: len("ที"), off: reg.stack['ี']}}},
		{"upper marks pulled left of ป's stroke", "ปี่", "ป",
			[]placedMark{
				{r: 'ี', at: len("ป"), off: markOffset{reg.tallDX, 0}},
				{r: '่', at: len("ป"), off: markOffset{reg.tallDX + reg.stack['ี'].dx, reg.stack['ี'].dy}},
			}},
		{"tone mark over sara am's nikhahit", "น้ำ", "นำ",
			[]placedMark{{r: '้', at: len("น"), off: reg.stack['ํ']}}},
		{"lower vowel under ฐ's tail", "ฐุ", "ฐ",
			[]placedMark{{r: 'ุ', at: len("ฐ"), off: reg.below['ฐ']}}},
		{"lower vowel under a plain consonant stays", "กุ", "กุ", nil},
	}
	for _, tc := range cases {
		plain, marks := positionThai(tc.in, "")
		if plain != tc.plain {
			t.Errorf("%s: plain = %q, want %q", tc.name, plain, tc.plain)
		}
		if len(marks) != len(tc.marks) {
			t.Fatalf("%s: marks = %+v, want %+v", tc.name, marks, tc.marks)
		}
		for i := range marks {
			if marks[i] != tc.marks[i] {
				t.Errorf("%s: mark %d = %+v, want %+v", tc.name, i, marks[i], tc.marks[i])
			}
		}
	}

	// Bold has its own (wider) offsets; the italic style draws the regular face.
	if _, marks := positionThai("ปี", "B"); len(marks) != 1 || marks[0].off.dx != sarabunThaiMarks["B"].tallDX {
		t.Errorf("bold ป + ี: %+v", marks)
	}
	if _, marks := positionThai("ปี", "I"); len(marks) != 1 || marks[0].off.dx != reg.tallDX {
		t.Errorf("italic ป + ี: %+v", marks)
	}
}

func TestThaiText_Renders(t *testing.T) {
	pdf := NewPDF()
	pdf.AddPage()
	for _, style := range []string{"", "B", "I"} {
		pdf.SetFont(PDFFont, style, 12)
		ThaiText(pdf, 20, 30, "เมื่อ ที่ เพิ่ม ปี่ ฝั่ง ฟื้น น้ำ ก็ ปั๊ม ฐุ ญู", style)
	}
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		t.Fatal(err)
	}
}
