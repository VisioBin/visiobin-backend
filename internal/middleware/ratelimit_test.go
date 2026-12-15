package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRateLimiterBlocksAfterLimitPerIP(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(3, time.Minute)
	rl.now = func() time.Time { return now }

	handler := rl.Middleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	do := func(remote string) int {
		req := httptest.NewRequest("POST", "/auth/login", nil)
		req.RemoteAddr = remote
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr.Code
	}

	for i := 1; i <= 3; i++ {
		if code := do("1.2.3.4:5678"); code != http.StatusOK {
			t.Fatalf("attempt %d: got %d, want 200", i, code)
		}
	}
	if code := do("1.2.3.4:5678"); code != http.StatusTooManyRequests {
		t.Errorf("4th attempt same IP: got %d, want 429", code)
	}
	if code := do("5.6.7.8:5678"); code != http.StatusOK {
		t.Errorf("different IP: got %d, want 200", code)
	}

	now = now.Add(time.Minute + time.Second)
	if code := do("1.2.3.4:5678"); code != http.StatusOK {
		t.Errorf("after window passes: got %d, want 200", code)
	}
}
