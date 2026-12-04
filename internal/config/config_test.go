package config

import "testing"

func TestLoadJWTExpiryHours(t *testing.T) {
	cases := map[string]int{
		"":    DefaultJWTExpiryHours,
		"8":   8,
		"720": 720,
		"0":   DefaultJWTExpiryHours, // would issue already-expired tokens
		"-5":  DefaultJWTExpiryHours,
		"abc": DefaultJWTExpiryHours,
		"24h": DefaultJWTExpiryHours,
		"1":   1,
	}
	for env, want := range cases {
		t.Setenv("JWT_EXPIRY_HOURS", env)
		if got := loadJWTExpiryHours(); got != want {
			t.Errorf("JWT_EXPIRY_HOURS=%q: got %d, want %d", env, got, want)
		}
	}
	if DefaultJWTExpiryHours != 24 {
		t.Errorf("DefaultJWTExpiryHours = %d, want 24", DefaultJWTExpiryHours)
	}
}
