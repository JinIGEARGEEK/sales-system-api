package utils

import (
	"strings"

	"github.com/go-pdf/fpdf"
)

// fpdf draws text glyph by glyph with no OpenType shaping, so Thai marks
// always land in the spot the font draws them by default — right for a
// plain consonant + vowel or tone mark, wrong when marks stack. Sarabun
// relies on its GPOS "mark"/"mkmk" anchors to lift a tone mark above an
// upper vowel (ที่, เมื่อ, เพิ่ม — unshaped, the tone mark hides inside the
// vowel and the word reads ที, เมือ, เพิม), to pull upper marks left of the
// tall stroke of ป ฝ ฟ, and to drop a lower vowel below the tail of ญ ฐ ฎ ฏ.
// ThaiText applies those same offsets by hand: the text is drawn without
// the marks that need moving, then each of those marks is drawn on its own
// at the shifted spot.
//
// The offsets below are Sarabun's own anchor deltas in font units (1/1000
// em), read from the embedded TTFs' GPOS tables (mark-to-base anchor minus
// the base's advance for the x shift; mark-to-mark anchor differences for
// stacking). Swapping the font means re-reading them.

type markOffset struct{ dx, dy float64 }

type thaiMarkMetrics struct {
	// tallDX: every upper mark over ป ฝ ฟ.
	tallDX float64
	// stack: a tone mark (or ์) on top of the given upper vowel / nikhahit.
	stack map[rune]markOffset
	// below: a lower vowel under the given tailed consonant.
	below map[rune]markOffset
}

var sarabunThaiMarks = map[string]thaiMarkMetrics{
	"": {
		tallDX: -140,
		stack: map[rune]markOffset{
			0x0E31: {-8, 344}, 0x0E34: {1, 330}, 0x0E35: {0, 376}, 0x0E36: {-8, 371},
			0x0E37: {-58, 376}, 0x0E47: {-158, 453}, 0x0E4D: {-14, 320},
		},
		below: map[rune]markOffset{0x0E0D: {-10, -261}, 0x0E0E: {0, -316}, 0x0E0F: {0, -316}, 0x0E10: {-6, -310}},
	},
	"B": {
		tallDX: -182,
		stack: map[rune]markOffset{
			0x0E31: {-20, 347}, 0x0E34: {0, 345}, 0x0E35: {0, 378}, 0x0E36: {3, 390},
			0x0E37: {-56, 378}, 0x0E47: {-161, 459}, 0x0E4D: {-12, 331},
		},
		below: map[rune]markOffset{0x0E0D: {-10, -286}, 0x0E0E: {0, -316}, 0x0E0F: {0, -316}, 0x0E10: {-9, -310}},
	},
}

// placedMark is a mark ThaiText draws separately: after the first `at`
// bytes of the remaining text, shifted by off.
type placedMark struct {
	r   rune
	at  int
	off markOffset
}

func isThaiUpperVowel(r rune) bool { return r == 0x0E31 || (r >= 0x0E34 && r <= 0x0E37) || r == 0x0E47 }
func isThaiTone(r rune) bool       { return r >= 0x0E48 && r <= 0x0E4C }
func isThaiLowerVowel(r rune) bool { return r >= 0x0E38 && r <= 0x0E3A }
func isThaiTallConsonant(r rune) bool {
	return r == 0x0E1B || r == 0x0E1D || r == 0x0E1F // ป ฝ ฟ
}

// positionThai splits s into the text fpdf can draw as is and the marks
// that need moving. style is the fpdf font style ("", "B"; "I" draws the
// regular face).
func positionThai(s, style string) (string, []placedMark) {
	metrics, ok := sarabunThaiMarks[style]
	if !ok {
		metrics = sarabunThaiMarks[""]
	}
	runes := []rune(s)
	var plain strings.Builder
	var marks []placedMark
	var base, upper rune
	for i, r := range runes {
		var off markOffset
		switch {
		case isThaiUpperVowel(r) || r == 0x0E4D:
			if isThaiTallConsonant(base) {
				off.dx = metrics.tallDX
			}
			upper = r
		case isThaiTone(r):
			if isThaiTallConsonant(base) {
				off.dx = metrics.tallDX
			}
			stackOn := upper
			if stackOn == 0 && i+1 < len(runes) && runes[i+1] == 0x0E33 {
				stackOn = 0x0E4D // ำ draws its nikhahit where the tone mark sits: น้ำ
			}
			if st, ok := metrics.stack[stackOn]; ok {
				off.dx += st.dx
				off.dy += st.dy
			}
		case isThaiLowerVowel(r):
			off = metrics.below[base]
		default:
			plain.WriteRune(r)
			base, upper = r, 0
			continue
		}
		if off == (markOffset{}) {
			plain.WriteRune(r)
		} else {
			marks = append(marks, placedMark{r: r, at: plain.Len(), off: off})
		}
	}
	return plain.String(), marks
}

// ThaiText draws s with its left end at x and baseline at y in the
// current font (PDFFont in style), with stacked Thai marks placed properly.
// The pieces are drawn in reading order — the text up to a moved mark, the
// mark, then the rest — so copying or searching the PDF still yields the
// original string (ที่, not ที with a stray ่ at the end of the line).
func ThaiText(pdf *fpdf.Fpdf, x, y float64, s, style string) {
	plain, marks := positionThai(s, style)
	if len(marks) == 0 {
		pdf.Text(x, y, plain)
		return
	}
	_, size := pdf.GetFontSize()
	drawn := 0
	for _, m := range marks {
		if m.at > drawn {
			pdf.Text(x+pdf.GetStringWidth(plain[:drawn]), y, plain[drawn:m.at])
			drawn = m.at
		}
		mx := x + pdf.GetStringWidth(plain[:m.at]) + m.off.dx*size/1000
		pdf.Text(mx, y-m.off.dy*size/1000, string(m.r))
	}
	if drawn < len(plain) {
		pdf.Text(x+pdf.GetStringWidth(plain[:drawn]), y, plain[drawn:])
	}
}
