package utils

import (
	"math"
	"strings"
)

var (
	thaiDigits    = [...]string{"", "หนึ่ง", "สอง", "สาม", "สี่", "ห้า", "หก", "เจ็ด", "แปด", "เก้า"}
	thaiPositions = [...]string{"", "สิบ", "ร้อย", "พัน", "หมื่น", "แสน"}
)

// BahtText spells a baht amount in Thai words the way Thai invoices and
// quotations print it under the total, matching Excel's BAHTTEXT:
// 1234.50 → "หนึ่งพันสองร้อยสามสิบสี่บาทห้าสิบสตางค์", 100 →
// "หนึ่งร้อยบาทถ้วน", 0 → "ศูนย์บาทถ้วน". The amount is taken to the nearest
// satang first (RoundSatang). Negative amounts get a "ลบ" prefix.
func BahtText(amount float64) string {
	amount = RoundSatang(amount)
	prefix := ""
	if amount < 0 {
		prefix, amount = "ลบ", -amount
	}
	total := int64(math.Round(amount * 100))
	baht, satang := total/100, total%100

	var b strings.Builder
	b.WriteString(prefix)
	switch {
	case baht > 0:
		b.WriteString(thaiNumber(baht))
		b.WriteString("บาท")
	case satang == 0:
		b.WriteString("ศูนย์บาท")
	}
	if satang == 0 {
		b.WriteString("ถ้วน")
	} else {
		b.WriteString(thaiNumber(satang))
		b.WriteString("สตางค์")
	}
	return b.String()
}

// thaiNumber reads a positive integer in Thai: six-digit groups joined by
// "ล้าน", with the "สิบ"/"ยี่สิบ"/"เอ็ด" special cases.
func thaiNumber(n int64) string {
	if n >= 1_000_000 {
		return thaiNumber(n/1_000_000) + "ล้าน" + thaiSixDigits(n%1_000_000, true)
	}
	return thaiSixDigits(n, false)
}

// thaiSixDigits reads 0–999,999. A trailing 1 reads "เอ็ด" whenever any
// higher digit precedes it — in this group or (hasHigher) a "ล้าน" group.
func thaiSixDigits(n int64, hasHigher bool) string {
	var b strings.Builder
	for pos := 5; pos >= 0; pos-- {
		d := (n / int64(math.Pow10(pos))) % 10
		if d == 0 {
			continue
		}
		switch {
		case pos == 1 && d == 1:
			b.WriteString("สิบ")
		case pos == 1 && d == 2:
			b.WriteString("ยี่สิบ")
		case pos == 0 && d == 1 && (n > 1 || hasHigher):
			b.WriteString("เอ็ด")
		default:
			b.WriteString(thaiDigits[d])
			b.WriteString(thaiPositions[pos])
		}
	}
	return b.String()
}
