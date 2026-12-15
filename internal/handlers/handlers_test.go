package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ifauze/visiobin/internal/middleware"
	"github.com/ifauze/visiobin/internal/models"
)

func TestIsValidPassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		want     bool
	}{
		{"empty", "", false},
		{"too short", "Abc1", false},
		{"7 chars", "Abcde1f", false},
		{"no uppercase", "abcdefg1", false},
		{"no lowercase", "ABCDEFG1", false},
		{"no digit", "Abcdefgh", false},
		{"valid minimum", "Abcdefg1", true},
		{"valid complex", "MyP@ssw0rd123", true},
		{"8 chars valid", "Passw0rd", true},
		{"long valid", "ThisIsAVeryL0ngPassword", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isValidPassword(tt.password); got != tt.want {
				t.Errorf("isValidPassword(%q) = %v, want %v", tt.password, got, tt.want)
			}
		})
	}
}

func TestValidRoles(t *testing.T) {
	validCases := []string{"admin", "operator", "manager", "technician"}
	invalidCases := []string{"", "guest", "superadmin", "root", "user", "Admin"}

	for _, role := range validCases {
		if !validRoles[role] {
			t.Errorf("validRoles[%q] should be true", role)
		}
	}

	for _, role := range invalidCases {
		if validRoles[role] {
			t.Errorf("validRoles[%q] should be false", role)
		}
	}
}

func TestClampFloat(t *testing.T) {
	tests := []struct {
		name string
		val  float64
		min  float64
		max  float64
		want float64
	}{
		{"within range", 50, 0, 100, 50},
		{"at min", 0, 0, 100, 0},
		{"at max", 100, 0, 100, 100},
		{"below min", -10, 0, 100, 0},
		{"above max", 150, 0, 100, 100},
		{"negative range", -5, -10, -1, -5},
		{"zero", 0, -100, 100, 0},
		{"float precision", 3.14159, 0, 5, 3.14159},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampFloat(tt.val, tt.min, tt.max); got != tt.want {
				t.Errorf("clampFloat(%v, %v, %v) = %v, want %v", tt.val, tt.min, tt.max, got, tt.want)
			}
		})
	}
}

func TestNormalizePredictedClass(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		wantClass string
		wantOK    bool
	}{
		{"canonical english organic", "organic", "organic", true},
		{"canonical english inorganic", "inorganic", "inorganic", true},
		{"uppercase indonesian organic", "ORGANIK", "organic", true},
		{"indonesian organic from edge device", "organik", "organic", true},
		{"mixed case indonesian inorganic", "Anorganik", "inorganic", true},
		{"indonesian inorganic from edge device", "anorganik", "inorganic", true},
		{"unknown label", "plastic", "", false},
		{"empty label", "", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotClass, gotOK := normalizePredictedClass(tt.value)
			if gotClass != tt.wantClass || gotOK != tt.wantOK {
				t.Errorf("normalizePredictedClass(%q) = (%q, %v), want (%q, %v)",
					tt.value, gotClass, gotOK, tt.wantClass, tt.wantOK)
			}
		})
	}
}

func TestPublicRegistrationRoleIsGuest(t *testing.T) {
	if got := publicRegistrationRole(); got != "guest" {
		t.Errorf("publicRegistrationRole() = %q, want %q (public register must not self-grant staff roles)", got, "guest")
	}
}

func requestWithRole(role string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	if role != "" {
		ctx := context.WithValue(req.Context(), middleware.UserContextKey, &middleware.JWTClaims{Role: role})
		req = req.WithContext(ctx)
	}
	return req
}

func TestCanExposeBinAPIKey(t *testing.T) {
	tests := []struct {
		name string
		role string
		want bool
	}{
		{"no claims", "", false},
		{"guest", "guest", false},
		{"operator", "operator", false},
		{"manager", "manager", false},
		{"admin", "admin", true},
		{"technician", "technician", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := canExposeBinAPIKey(requestWithRole(tt.role)); got != tt.want {
				t.Errorf("canExposeBinAPIKey(role=%q) = %v, want %v", tt.role, got, tt.want)
			}
		})
	}
}

func requestWithAuthenticatedBin(binID string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/test", nil)
	if binID != "" {
		ctx := context.WithValue(req.Context(), middleware.BinContextKey, &models.Bin{ID: binID})
		req = req.WithContext(ctx)
	}
	return req
}

func TestBinMatchesAuthenticatedBin(t *testing.T) {
	tests := []struct {
		name        string
		authBinID   string
		requestBin  string
		want        bool
	}{
		{"same bin", "bin-a", "bin-a", true},
		{"different bin is spoofing", "bin-a", "bin-b", false},
		{"empty request bin", "bin-a", "", false},
		{"no authenticated bin in context fails closed", "", "bin-a", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := binMatchesAuthenticatedBin(requestWithAuthenticatedBin(tt.authBinID), tt.requestBin); got != tt.want {
				t.Errorf("binMatchesAuthenticatedBin(auth=%q, bin=%q) = %v, want %v", tt.authBinID, tt.requestBin, got, tt.want)
			}
		})
	}
}

type fakePinger struct{ err error }

func (f fakePinger) Ping(_ context.Context) error { return f.err }

func TestHealthCheckReflectsDBPing(t *testing.T) {
	for _, tt := range []struct {
		name   string
		pinger HealthPinger
		want   int
	}{
		{"db ok", fakePinger{}, http.StatusOK},
		{"db down", fakePinger{err: errors.New("connection refused")}, http.StatusServiceUnavailable},
		{"no pinger configured", nil, http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			HealthCheck(tt.pinger)(rr, httptest.NewRequest(http.MethodGet, "/health", nil))
			if rr.Code != tt.want {
				t.Errorf("HealthCheck status = %d, want %d (body=%s)", rr.Code, tt.want, rr.Body.String())
			}
		})
	}
}

func TestCSVSafeCell(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"normal", "normal"},
		{"", ""},
		{"=cmd|' /C calc'!A0", "'=cmd|' /C calc'!A0"},
		{"+2+2", "'+2+2"},
		{"-5", "'-5"},
		{"@SUM(A1:A9)", "'@SUM(A1:A9)"},
		{" =cmd", "' =cmd"},
		{"\t=cmd", "'\t=cmd"},
	}
	for _, tt := range tests {
		if got := csvSafeCell(tt.in); got != tt.want {
			t.Errorf("csvSafeCell(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseLimit(t *testing.T) {
	tests := []struct {
		raw     string
		def     int
		max     int
		want    int
	}{
		{"", 100, 1000, 100},
		{"250", 100, 1000, 250},
		{"1000000", 100, 1000, 1000},
		{"0", 100, 1000, 100},
		{"-5", 100, 1000, 100},
		{"abc", 50, 200, 50},
		{"999", 50, 200, 200},
	}
	for _, tt := range tests {
		if got := parseLimit(tt.raw, tt.def, tt.max); got != tt.want {
			t.Errorf("parseLimit(%q,%d,%d) = %d, want %d", tt.raw, tt.def, tt.max, got, tt.want)
		}
	}
}

func strptr(s string) *string { return &s }

func TestMergeProfileUpdate(t *testing.T) {
	cur := &models.User{FullName: "Old Name", Email: "old@example.com"}
	tests := []struct {
		name     string
		req      models.UpdateProfileRequest
		wantFull string
		wantMail string
		wantErr  bool
	}{
		{"both omitted keep current", models.UpdateProfileRequest{}, "Old Name", "old@example.com", false},
		{"full_name only", models.UpdateProfileRequest{FullName: strptr("New Name")}, "New Name", "old@example.com", false},
		{"email only", models.UpdateProfileRequest{Email: strptr("new@example.com")}, "Old Name", "new@example.com", false},
		{"empty email rejected", models.UpdateProfileRequest{Email: strptr("")}, "", "", true},
		{"email without at rejected", models.UpdateProfileRequest{Email: strptr("notanemail")}, "", "", true},
		{"empty full_name allowed (explicit clear)", models.UpdateProfileRequest{FullName: strptr("")}, "", "old@example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			full, mail, errMsg := mergeProfileUpdate(tt.req, cur)
			if tt.wantErr {
				if errMsg == "" {
					t.Errorf("expected validation error, got full=%q mail=%q", full, mail)
				}
				return
			}
			if errMsg != "" {
				t.Fatalf("unexpected validation error: %s", errMsg)
			}
			if full != tt.wantFull || mail != tt.wantMail {
				t.Errorf("mergeProfileUpdate = (%q,%q), want (%q,%q)", full, mail, tt.wantFull, tt.wantMail)
			}
		})
	}
}

// Wiring check: both ingest handlers must reject a body bin_id that does
// not belong to the presented API key before touching the repositories
// (a zero-value BinHandler is safe here because the guard runs first).
func TestIngestHandlersRejectMismatchedBin(t *testing.T) {
	h := &BinHandler{}
	tests := []struct {
		name string
		path string
		body string
		fn   http.HandlerFunc
	}{
		{"telemetry", "/telemetry", `{"bin_id":"bin-b"}`, h.IngestTelemetry},
		{"classification", "/classifications", `{"bin_id":"bin-b","predicted_class":"organic"}`, h.LogClassification},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader(tt.body))
			ctx := context.WithValue(req.Context(), middleware.BinContextKey, &models.Bin{ID: "bin-a"})
			rr := httptest.NewRecorder()
			tt.fn(rr, req.WithContext(ctx))
			if rr.Code != http.StatusForbidden {
				t.Errorf("expected 403 for bin_id mismatch, got %d (%s)", rr.Code, rr.Body.String())
			}
			if !strings.Contains(rr.Body.String(), "does not match authenticated API key") {
				t.Errorf("expected mismatch message, got %s", rr.Body.String())
			}
		})
	}
}
