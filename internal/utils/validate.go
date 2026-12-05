package utils

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	websiteHostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	phonePattern       = regexp.MustCompile(`^[0-9+()\-\s.,/#*]+$`)
	// An extension marker: "ต่อ 101", "ext. 12", "x12".
	phoneExtension = regexp.MustCompile(`(?i)ต่อ|ext\.?|x`)
	phoneDigit     = regexp.MustCompile(`[0-9]`)
)

// IsValidWebsiteDomain checks an already-extracted domain (utils.ExtractDomain)
// against websiteHostPattern. Takes the domain rather than the raw
// Website/URL string so CompanyHandler — which needs the extracted domain
// anyway, to store in Company.Domain — can extract it once and validate that
// same value, instead of paying for ExtractDomain's parsing twice per
// request. Deliberately not a strict RFC 1034 validator — the goal is
// catching "not a website" typos (blank text, half-pasted strings), not
// bouncing valid-but-unusual real-world domains. Doesn't itself treat an
// empty domain as valid (an empty string never matches websiteHostPattern);
// CompanyHandler only calls this when form.Website != "" in the first place,
// so an optional/omitted website never reaches here at all.
func IsValidWebsiteDomain(domain string) bool {
	return websiteHostPattern.MatchString(domain)
}

// IsValidEmail is a lenient format check for Contact.Email — empty is valid
// (optional field). Shares isValidEmailAddress (validation.go) with
// IsValidCompanyEmail rather than a separate hand-rolled regex — net/mail's
// parser handles real RFC 5322 edge cases (quoted local parts, comments,
// etc.) a regex would get wrong in one direction or the other. Unlike
// IsValidCompanyEmail, there's no domain restriction — any syntactically
// valid address is accepted.
func IsValidEmail(v string) bool {
	if v == "" {
		return true
	}
	return isValidEmailAddress(v)
}

// IsValidPhone is a lenient format check for Contact.Phone; empty is valid.
// Accepts digits, spaces and + - ( ) . , / # *, an extension marker ("ต่อ",
// "ext", "x": "02-123-4567 ต่อ 101") and more than one number ("02-xxx-xxxx,
// 081-xxx-xxxx"). Needs at least 6 digits and at most 40 characters, so
// obvious non-phone text ("n/a", a full sentence) still isn't stored as one.
func IsValidPhone(v string) bool {
	if v == "" {
		return true
	}
	if utf8.RuneCountInString(v) > 40 || len(phoneDigit.FindAllString(v, -1)) < 6 {
		return false
	}
	return phonePattern.MatchString(strings.TrimSpace(phoneExtension.ReplaceAllString(v, " ")))
}
