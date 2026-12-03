package utils

import "testing"

func TestNormalizeTaxID(t *testing.T) {
	cases := map[string]string{
		"0105555555555":      "0105555555555",
		"0-1055-55555-55-5":  "0105555555555",
		" 0105 555 555 555 ": "0105555555555",
		"0105 555–555555":    "0105555555555",
		"TH0105555555555":    "TH0105555555555",
		"--":                 "",
		"":                   "",
	}
	for in, want := range cases {
		if got := NormalizeTaxID(in); got != want {
			t.Errorf("NormalizeTaxID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsValidThaiTaxID(t *testing.T) {
	valid := []string{"0107544000108", "0105559999996"}
	invalid := []string{"0107544000109", "010754400010", "01075440001080", "01075440001a8", "", "0-1075-44000-10-8"}
	for _, v := range valid {
		if !IsValidThaiTaxID(v) {
			t.Errorf("IsValidThaiTaxID(%q) = false, want true", v)
		}
	}
	for _, v := range invalid {
		if IsValidThaiTaxID(v) {
			t.Errorf("IsValidThaiTaxID(%q) = true, want false", v)
		}
	}
}
