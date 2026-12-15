package services

import (
	"strings"
	"testing"
	"unicode/utf8"
)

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
