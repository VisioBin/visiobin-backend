package services

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestIsStaleFCMToken(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"unregistered token", fmt.Errorf("FCM send failed: messaging/registration-token-not-registered"), true},
		{"sender id mismatch", fmt.Errorf("messaging/sender-id-mismatch"), true},
		{"invalid argument token", fmt.Errorf("messaging/invalid-argument"), true},
		{"quota exceeded is transient", fmt.Errorf("messaging/quota-exceeded"), false},
		{"network error", fmt.Errorf("dial tcp: connection refused"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isStaleFCMToken(tt.err); got != tt.want {
				t.Errorf("isStaleFCMToken(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestTruncateRunes(t *testing.T) {
	// 150 two-byte runes: byte-slicing at 97 would split a rune and produce
	// invalid UTF-8; rune-aware truncation must not.
	long := strings.Repeat("é", 150)
	got := truncateRunes(long, 100)
	if !utf8.ValidString(got) {
		t.Fatalf("truncated output is not valid UTF-8: %q", got)
	}
	if n := len([]rune(got)); n != 100 {
		t.Errorf("rune count = %d, want 100", n)
	}
	if !strings.HasSuffix(got, "...") {
		t.Errorf("truncated output must end with ..., got %q", got)
	}

	short := "halo bin penuh"
	if got := truncateRunes(short, 100); got != short {
		t.Errorf("short string changed: %q", got)
	}
	if got := truncateRunes("abcdef", 3); got != "..." {
		t.Errorf("max=3 should be just the truncation marker, got %q", got)
	}
}
