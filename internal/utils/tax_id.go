package utils

import (
	"strings"
	"unicode"
)

// NormalizeTaxID drops the spaces and dashes people type inside a tax ID
// ("0-1055-55555-55-5", "0105 555 555 555"), so one tax ID is always stored,
// and matched by ?tax_id=, the same way. Any Unicode space or dash counts,
// since pasted values often carry a non-breaking space or an en dash. Other
// characters are kept: this is not a format check.
func NormalizeTaxID(v string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Pd, r) {
			return -1
		}
		return r
	}, v)
}

// IsValidThaiTaxID reports whether v (already normalized) is a 13-digit Thai
// tax ID with a correct mod-11 check digit — the same scheme for juristic
// and personal IDs, and the same check as the staff UI's isValidThaiTaxId.
func IsValidThaiTaxID(v string) bool {
	if len(v) != 13 {
		return false
	}
	sum := 0
	for i := 0; i < 13; i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
		if i < 12 {
			sum += int(v[i]-'0') * (13 - i)
		}
	}
	return (11-sum%11)%10 == int(v[12]-'0')
}
