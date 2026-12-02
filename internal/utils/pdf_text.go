package utils

import (
	"strings"

	"github.com/go-pdf/fpdf"
)

// WrapText splits text into lines no wider than width (mm) in the pdf's
// current font, for drawing line by line with Cell. Explicit newlines are
// kept, and lines break at a space where one fits. Thai is written without
// spaces between words, so a run too long for one line breaks between
// character clusters instead — never in front of a vowel or tone mark that
// sits on the consonant before it, and never right after a leading vowel
// (เ แ โ ใ ไ), which fpdf's own MultiCell/SplitLines would happily do,
// leaving a floating mark at the start of a line.
func WrapText(pdf *fpdf.Fpdf, text string, width float64) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\t", " ")
	var lines []string
	for _, para := range strings.Split(text, "\n") {
		lines = append(lines, wrapParagraph(pdf, strings.TrimRight(para, " "), width)...)
	}
	return lines
}

func wrapParagraph(pdf *fpdf.Fpdf, para string, width float64) []string {
	if para == "" {
		return []string{""}
	}
	clusters := textClusters(para)
	widths := make([]float64, len(clusters))
	for i, c := range clusters {
		widths[i] = pdf.GetStringWidth(c)
	}

	var lines []string
	start := 0
	for start < len(clusters) {
		lineWidth, lastSpace, i := 0.0, -1, start
		for ; i < len(clusters); i++ {
			if lineWidth+widths[i] > width && i > start {
				break
			}
			lineWidth += widths[i]
			if clusters[i] == " " {
				lastSpace = i
			}
		}
		if i == len(clusters) {
			lines = append(lines, strings.Join(clusters[start:], ""))
			break
		}
		end := i
		if lastSpace > start {
			end = lastSpace
		}
		lines = append(lines, strings.TrimRight(strings.Join(clusters[start:end], ""), " "))
		start = end
		for start < len(clusters) && clusters[start] == " " {
			start++
		}
	}
	return lines
}

// textClusters cuts s into the smallest pieces a line may break between:
// a Thai base character keeps its following vowel/tone marks and trailing
// vowels (ะ า ำ ๅ ๆ), and a leading vowel stays with the consonant after
// it. Every other rune (Latin, digits, spaces) is its own piece.
func textClusters(s string) []string {
	var clusters []string
	var cur []rune
	prevLeading := false
	for _, r := range s {
		if len(cur) > 0 && !prevLeading && !thaiAttachesToPrevious(r) {
			clusters = append(clusters, string(cur))
			cur = cur[:0]
		}
		cur = append(cur, r)
		prevLeading = r >= 0x0E40 && r <= 0x0E44
	}
	if len(cur) > 0 {
		clusters = append(clusters, string(cur))
	}
	return clusters
}

// thaiAttachesToPrevious reports Thai runes that can't start a line: the
// above/below vowels and tone marks (combining), and the trailing vowels
// and repetition mark.
func thaiAttachesToPrevious(r rune) bool {
	switch {
	case r == 0x0E30, r == 0x0E31, r == 0x0E32, r == 0x0E33: // ะ ั า ำ
		return true
	case r >= 0x0E34 && r <= 0x0E3A: // ิ ี ึ ื ุ ู ฺ
		return true
	case r == 0x0E45, r == 0x0E46: // ๅ ๆ
		return true
	case r >= 0x0E47 && r <= 0x0E4E: // ็ ่ ้ ๊ ๋ ์ ํ ๎
		return true
	}
	return false
}
