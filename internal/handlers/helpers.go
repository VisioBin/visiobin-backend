package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// startTime digunakan untuk menghitung uptime server
var startTime = time.Now()

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	// Log errors (4xx and 5xx)
	if status >= 400 {
		slog.Warn("API Error Response", "status", status, "data", data)
	}

	json.NewEncoder(w).Encode(data)
}

// HealthPinger abstracts the DB pool ping for the health endpoint.
type HealthPinger interface {
	Ping(ctx context.Context) error
}

// HealthCheck handler untuk monitoring dan Docker HEALTHCHECK.
// Endpoint: GET /health (tanpa autentikasi). Reports 503 degraded when
// the database cannot be reached instead of always claiming "ok", so
// monitors stop routing traffic to a dead backend.
func HealthCheck(pinger HealthPinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uptime := time.Since(startTime)
		payload := map[string]interface{}{
			"success":    true,
			"status":     "ok",
			"service":    "VisioBin API",
			"version":    "1.0.0",
			"uptime_sec": int(uptime.Seconds()),
		}

		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if pinger == nil || pinger.Ping(ctx) != nil {
			payload["success"] = false
			payload["status"] = "degraded"
			writeJSON(w, http.StatusServiceUnavailable, payload)
			return
		}

		writeJSON(w, http.StatusOK, payload)
	}
}

// parseLimit parses a ?limit= query value with a default and a hard cap.
func parseLimit(raw string, def, max int) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// csvSafeCell neutralizes spreadsheet formula injection: cells whose first
// non-space character is =, +, - or @ are prefixed with a single quote so
// spreadsheet apps treat them as text, not formulas.
func csvSafeCell(s string) string {
	trimmed := strings.TrimLeft(s, " \t\r")
	if trimmed == "" {
		return s
	}
	switch trimmed[0] {
	case '=', '+', '-', '@':
		return "'" + s
	}
	return s
}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// isUUIDFormat reports whether s looks like a canonical UUID. Used to
// reject malformed IDs with 400 instead of a Postgres cast error (500).
func isUUIDFormat(s string) bool {
	return uuidRE.MatchString(s)
}

// clampFloat limits a value to the range [min, max]
func clampFloat(val, min, max float64) float64 {
	if val < min {
		return min
	}
	if val > max {
		return max
	}
	return val
}

// normalizePredictedClass maps accepted class labels onto the canonical English
// values stored in classification_logs; dashboard analytics filter on those.
func normalizePredictedClass(value string) (string, bool) {
	switch strings.ToLower(value) {
	case "organic", "organik":
		return "organic", true
	case "inorganic", "anorganik":
		return "inorganic", true
	default:
		return "", false
	}
}
