package utils

import "testing"

func TestIsValidPhone(t *testing.T) {
	valid := []string{
		"", "0812345678", "+66-2-000-0000", "(02) 000 0000",
		"02-123-4567 ต่อ 101", "02-123-4567 ext. 12", "02 123 4567 x12", "02-123-4567 #12",
		"02-123-4567, 081-234-5678", "02-123-4567/8",
	}
	for _, v := range valid {
		if !IsValidPhone(v) {
			t.Errorf("IsValidPhone(%q) = false, want true", v)
		}
	}
	invalid := []string{"call me", "n/a", "12345", "phone 0812345678", "0812345678, 0812345678, 0812345678, 0812345678"}
	for _, v := range invalid {
		if IsValidPhone(v) {
			t.Errorf("IsValidPhone(%q) = true, want false", v)
		}
	}
}

func TestCompanyDomain(t *testing.T) {
	cases := map[string]string{
		"https://www.acme.co.th/about":    "acme.co.th",
		"https://www.facebook.com/shopA":  "",
		"m.facebook.com/shopB":            "",
		"https://line.me/R/ti/p/@shop":    "",
		"https://shopee.co.th/myshop":     "",
		"https://myshop.wixsite.com/home": "",
		"https://notfacebook.com":         "notfacebook.com",
		"":                                "",
	}
	for in, want := range cases {
		if got := CompanyDomain(in); got != want {
			t.Errorf("CompanyDomain(%q) = %q, want %q", in, got, want)
		}
	}
}
