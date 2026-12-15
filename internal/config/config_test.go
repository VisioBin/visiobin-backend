package config

import (
	"net/url"
	"testing"
)

func TestBuildDatabaseURLRoundTripsSpecialChars(t *testing.T) {
	raw := buildDatabaseURL("postgres", "p@ss/w:rd?x&y", "db.internal", "5432", "visiobin", "disable")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	if pw, ok := u.User.Password(); !ok || pw != "p@ss/w:rd?x&y" {
		t.Errorf("password round-trip = %q (ok=%v), want original", pw, ok)
	}
	if u.Host != "db.internal:5432" {
		t.Errorf("host = %q, want db.internal:5432", u.Host)
	}
	if u.Path != "/visiobin" || u.Query().Get("sslmode") != "disable" {
		t.Errorf("path/query = %q %q", u.Path, u.RawQuery)
	}
}

func TestValidateDBPassword(t *testing.T) {
	tests := []struct {
		name   string
		value  string
		wantOK bool
	}{
		{"empty means no password auth configured", "", true},
		{"docker default postgres", "postgres", false},
		{"capitalized Postgres", "Postgres", false},
		{"generic password", "password", false},
		{"contains change_me marker", "db_change_me_123", false},
		{"strong unique password", "xK9mQ2vLp7zz!42", true},
		{"long passphrase", "correct-horse-battery-staple", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDBPassword(tt.value)
			if tt.wantOK && err != nil {
				t.Errorf("validateDBPassword(%q) = %v, want accepted", tt.value, err)
			}
			if !tt.wantOK && err == nil {
				t.Errorf("validateDBPassword(%q) accepted, want rejected", tt.value)
			}
		})
	}
}

func TestValidateSecretValue(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  bool // true = accepted
	}{
		{"empty", "", false},
		{"jwt placeholder from .env.example", "your_super_secret_key_change_me", false},
		{"api key placeholder from .env.example", "your_iot_api_key_change_me", false},
		{"contains change_me", "abc_change_me_xyz_123456", false},
		{"too short", "short-secret", false},
		{"valid jwt secret", "a1b2c3d4e5f6a7b8c9d0e1f2", true},
		{"valid generated bin api key shape", "vbin-0123456789abcdef", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSecretValue("TEST_SECRET", tt.value)
			if tt.want && err != nil {
				t.Errorf("validateSecretValue(%q) = %v, want accepted", tt.value, err)
			}
			if !tt.want && err == nil {
				t.Errorf("validateSecretValue(%q) accepted, want rejected", tt.value)
			}
		})
	}
}
