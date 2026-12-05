package utils

import "strings"

// ExtractDomain normalizes a website value down to a bare, lowercase domain
// for comparison purposes: strips scheme (http/https), a leading "www.", any
// path/query/fragment, and a trailing slash. Returns "" if website is blank
// or has no discernible host. Used both to populate Company.Domain at write
// time and to backfill it for pre-existing rows (internal/database).
func ExtractDomain(website string) string {
	s := strings.TrimSpace(strings.ToLower(website))
	if s == "" {
		return ""
	}
	if idx := strings.Index(s, "://"); idx != -1 {
		s = s[idx+3:]
	}
	// Drop path/query/fragment.
	if idx := strings.IndexAny(s, "/?#"); idx != -1 {
		s = s[:idx]
	}
	// Drop userinfo if present (rare in a website column, but be safe).
	if idx := strings.LastIndex(s, "@"); idx != -1 {
		s = s[idx+1:]
	}
	// Drop port.
	if idx := strings.LastIndex(s, ":"); idx != -1 {
		s = s[:idx]
	}
	s = strings.TrimPrefix(s, "www.")
	s = strings.TrimSuffix(s, ".")
	return s
}

// sharedWebsiteHosts are platforms many unrelated businesses use as their
// "website" (a Facebook page, LINE OA, a marketplace shop, a free site
// builder). Their host says nothing about which company it is, so it is
// never used as a company's identity: two shops on facebook.com are not
// duplicates. Subdomains match too (m.facebook.com, shop.wixsite.com).
var sharedWebsiteHosts = []string{
	"facebook.com", "fb.com", "fb.me", "instagram.com", "tiktok.com", "youtube.com", "youtu.be",
	"x.com", "twitter.com", "linkedin.com", "line.me", "lin.ee", "linktr.ee",
	"shopee.co.th", "shopee.com", "lazada.co.th", "lazada.com",
	"wixsite.com", "wix.com", "blogspot.com", "wordpress.com", "sites.google.com",
	"google.com", "goo.gl", "business.site", "linkin.bio", "bit.ly",
}

// IsSharedWebsiteHost reports whether domain (from ExtractDomain) is one of
// sharedWebsiteHosts or a subdomain of one.
func IsSharedWebsiteHost(domain string) bool {
	for _, h := range sharedWebsiteHosts {
		if domain == h || strings.HasSuffix(domain, "."+h) {
			return true
		}
	}
	return false
}

// CompanyDomain is the Company.Domain stored for a website: ExtractDomain,
// blank for a shared host (IsSharedWebsiteHost), so the one-company-per-
// domain rule and import/merge matching only ever apply to a company's own
// domain.
func CompanyDomain(website string) string {
	d := ExtractDomain(website)
	if IsSharedWebsiteHost(d) {
		return ""
	}
	return d
}

// SharedWebsiteHosts returns a copy of the shared-host list (for clearing
// Company.Domain on rows stored before the list existed).
func SharedWebsiteHosts() []string {
	return append([]string(nil), sharedWebsiteHosts...)
}
