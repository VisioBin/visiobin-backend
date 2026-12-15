package middleware

import (
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/ifauze/visiobin/internal/models"
)

// RateLimiter is a minimal per-IP fixed-window limiter for unauthenticated
// endpoints (login/register/refresh). It is deliberately in-memory: the
// deployment is a single backend process, and a distributed limiter would
// be complexity the current scale does not need.
type RateLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	limit  int
	window time.Duration
	now    func() time.Time
}

func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		hits:   make(map[string][]time.Time),
		limit:  limit,
		window: window,
		now:    time.Now,
	}
}

func (rl *RateLimiter) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !rl.allow(clientIP(r)) {
				writeJSON(w, http.StatusTooManyRequests, models.APIResponse{
					Success: false,
					Message: "Too many requests, please try again shortly",
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (rl *RateLimiter) allow(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := rl.now()
	cutoff := now.Add(-rl.window)
	hits := rl.hits[ip]
	kept := hits[:0]
	for _, t := range hits {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	hits = kept

	if len(hits) >= rl.limit {
		rl.hits[ip] = hits
		return false
	}
	rl.hits[ip] = append(hits, now)
	rl.sweepExpired(now)
	return true
}

// sweepExpired bounds memory when many distinct IPs appear (e.g. internet
// scanners): when the map grows large, drop IPs with no hits in window.
func (rl *RateLimiter) sweepExpired(now time.Time) {
	if len(rl.hits) <= 1024 {
		return
	}
	cutoff := now.Add(-rl.window)
	for ip, hits := range rl.hits {
		latest := time.Time{}
		for _, t := range hits {
			if t.After(latest) {
				latest = t
			}
		}
		if !latest.After(cutoff) {
			delete(rl.hits, ip)
		}
	}
}

// clientIP returns the TCP peer IP. Forwarded headers are not trusted: with
// no reverse proxy in the deployment, X-Forwarded-For is attacker-controlled.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
