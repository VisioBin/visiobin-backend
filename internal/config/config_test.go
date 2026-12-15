package config

import "testing"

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
