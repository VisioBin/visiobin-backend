package database

import "testing"

func TestGenerateBootstrapPassword(t *testing.T) {
	a := generateBootstrapPassword()
	b := generateBootstrapPassword()
	if len(a) < 32 {
		t.Errorf("generated password too short: len=%d, want >=32", len(a))
	}
	if a == b {
		t.Errorf("two generated passwords must differ, both were %q", a)
	}
}
