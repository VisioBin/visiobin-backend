package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ifauze/visiobin/internal/models"
	"github.com/jackc/pgx/v5"
)

type stubUserLookup struct {
	users map[string]*models.User
	err   error
}

func (s stubUserLookup) GetByID(_ context.Context, id string) (*models.User, error) {
	if s.err != nil {
		return nil, s.err
	}
	u, ok := s.users[id]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return u, nil
}

func lookupFor(users ...*models.User) stubUserLookup {
	m := make(map[string]*models.User, len(users))
	for _, u := range users {
		m[u.ID] = u
	}
	return stubUserLookup{users: m}
}

func TestGenerateToken(t *testing.T) {
	user := &models.User{
		ID:       "test-id-123",
		Username: "testuser",
		Role:     "operator",
	}

	secret := "test-secret-key-for-jwt"
	expiryHours := 24

	token, err := GenerateToken(user, secret, expiryHours)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	if token == "" {
		t.Fatal("GenerateToken returned empty token")
	}

	// Token should be a valid JWT (3 parts separated by dots)
	parts := 0
	for _, c := range token {
		if c == '.' {
			parts++
		}
	}
	if parts != 2 {
		t.Errorf("Token should have 3 parts (2 dots), got %d dots", parts)
	}
}

func TestJWTAuth_ValidToken(t *testing.T) {
	secret := "test-secret-key-for-jwt"
	user := &models.User{
		ID:       "user-123",
		Username: "testuser",
		Role:     "admin",
	}

	token, err := GenerateToken(user, secret, 24)
	if err != nil {
		t.Fatalf("Failed to generate token: %v", err)
	}

	handler := JWTAuth(secret, lookupFor(user))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := GetUserClaims(r)
		if claims == nil {
			t.Error("Claims should not be nil for valid token")
			return
		}
		if claims.UserID != "user-123" {
			t.Errorf("Expected UserID 'user-123', got '%s'", claims.UserID)
		}
		if claims.Username != "testuser" {
			t.Errorf("Expected Username 'testuser', got '%s'", claims.Username)
		}
		if claims.Role != "admin" {
			t.Errorf("Expected Role 'admin', got '%s'", claims.Role)
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rr.Code)
	}
}

func TestJWTAuth_MissingToken(t *testing.T) {
	secret := "test-secret"
	handler := JWTAuth(secret, stubUserLookup{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("Handler should not be called without token")
	}))

	req := httptest.NewRequest("GET", "/test", nil)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Errorf("Expected status 401, got %d", rr.Code)
	}
}

func TestJWTAuth_InvalidToken(t *testing.T) {
	secret := "test-secret"
	handler := JWTAuth(secret, stubUserLookup{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("Handler should not be called with invalid token")
	}))

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer invalid.token.here")
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Errorf("Expected status 401, got %d", rr.Code)
	}
}

func TestJWTAuth_ExpiredToken(t *testing.T) {
	secret := "test-secret"
	user := &models.User{
		ID:       "user-expired",
		Username: "expired",
		Role:     "operator",
	}

	// Generate token with 0 hours expiry (already expired)
	_ = time.Now() // reference time
	token, err := GenerateToken(user, secret, 0)
	if err != nil {
		t.Fatalf("Failed to generate token: %v", err)
	}

	handler := JWTAuth(secret, lookupFor(user))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("Handler should not be called with expired token")
	}))

	// Wait a tiny bit to ensure expiry
	time.Sleep(100 * time.Millisecond)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Errorf("Expected status 401, got %d", rr.Code)
	}
}

func TestJWTAuth_QueryParam(t *testing.T) {
	secret := "test-secret"
	user := &models.User{
		ID:       "user-query",
		Username: "queryuser",
		Role:     "operator",
	}

	token, err := GenerateToken(user, secret, 24)
	if err != nil {
		t.Fatalf("Failed to generate token: %v", err)
	}

	handler := JWTAuth(secret, lookupFor(user))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := GetUserClaims(r)
		if claims == nil {
			t.Error("Claims should not be nil for valid query param token")
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/api/v1/classifications/export?token="+token, nil)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rr.Code)
	}
}

func TestRequireRole_Allowed(t *testing.T) {
	secret := "test-secret"
	user := &models.User{
		ID:       "admin-user",
		Username: "admin",
		Role:     "admin",
	}

	token, _ := GenerateToken(user, secret, 24)

	handler := JWTAuth(secret, lookupFor(user))(
		RequireRole("admin", "technician")(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}),
		),
	)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200 for admin role, got %d", rr.Code)
	}
}

func TestRequireRole_Forbidden(t *testing.T) {
	secret := "test-secret"
	user := &models.User{
		ID:       "operator-user",
		Username: "operator",
		Role:     "operator",
	}

	token, _ := GenerateToken(user, secret, 24)

	handler := JWTAuth(secret, lookupFor(user))(
		RequireRole("admin")(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Error("Handler should not be called for unauthorized role")
			}),
		),
	)

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Errorf("Expected status 403 for operator accessing admin-only, got %d", rr.Code)
	}
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
}

func bearerReq(token string) *http.Request {
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func TestJWTAuth_RejectsRefreshTokenAsAccess(t *testing.T) {
	secret := "test-secret"
	user := &models.User{ID: "user-rt", Username: "rt", Role: "operator"}
	refresh, err := GenerateRefreshToken(user.ID, secret)
	if err != nil {
		t.Fatalf("GenerateRefreshToken: %v", err)
	}
	rr := httptest.NewRecorder()
	JWTAuth(secret, lookupFor(user))(okHandler()).ServeHTTP(rr, bearerReq(refresh))
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("refresh token as access: got %d, want 401", rr.Code)
	}
}

func TestJWTAuth_RejectsTokenOfDeletedUser(t *testing.T) {
	secret := "test-secret"
	user := &models.User{ID: "deleted-user", Username: "gone", Role: "operator"}
	token, _ := GenerateToken(user, secret, 24)
	rr := httptest.NewRecorder()
	JWTAuth(secret, stubUserLookup{})(okHandler()).ServeHTTP(rr, bearerReq(token))
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("deleted user token: got %d, want 401", rr.Code)
	}
}

func TestJWTAuth_UsesCurrentDBRoleAfterDemotion(t *testing.T) {
	secret := "test-secret"
	tokenUser := &models.User{ID: "demoted", Username: "d", Role: "admin"}
	token, _ := GenerateToken(tokenUser, secret, 24)
	dbUser := &models.User{ID: "demoted", Username: "d", Role: "guest"}

	var seenRole string
	h := JWTAuth(secret, lookupFor(dbUser))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenRole = GetUserClaims(r).Role
		w.WriteHeader(http.StatusOK)
	}))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, bearerReq(token))
	if rr.Code != http.StatusOK || seenRole != "guest" {
		t.Errorf("demoted admin: code=%d seenRole=%q, want 200/guest (DB role is authoritative)", rr.Code, seenRole)
	}

	adminOnly := JWTAuth(secret, lookupFor(dbUser))(RequireRole("admin")(okHandler()))
	rr2 := httptest.NewRecorder()
	adminOnly.ServeHTTP(rr2, bearerReq(token))
	if rr2.Code != http.StatusForbidden {
		t.Errorf("demoted admin on admin-only route: got %d, want 403", rr2.Code)
	}
}

func TestJWTAuth_DBErrorReturns503(t *testing.T) {
	secret := "test-secret"
	user := &models.User{ID: "user-err", Username: "e", Role: "operator"}
	token, _ := GenerateToken(user, secret, 24)
	lookup := stubUserLookup{err: errors.New("connection refused")}
	rr := httptest.NewRecorder()
	JWTAuth(secret, lookup)(okHandler()).ServeHTTP(rr, bearerReq(token))
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("DB lookup failure: got %d, want 503", rr.Code)
	}
}

func TestJWTAuth_SyntheticGuestSkipsLookup(t *testing.T) {
	secret := "test-secret"
	user := &models.User{ID: "guest-abc12345", Username: "guest-abc12345", Role: "guest"}
	token, _ := GenerateToken(user, secret, 24)
	rr := httptest.NewRecorder()
	// No DB row exists for synthetic guest sessions; they must still pass.
	JWTAuth(secret, stubUserLookup{})(okHandler()).ServeHTTP(rr, bearerReq(token))
	if rr.Code != http.StatusOK {
		t.Errorf("synthetic guest token: got %d, want 200", rr.Code)
	}
}

func TestJWTAuth_QueryTokenRejectedOutsideExport(t *testing.T) {
	secret := "test-secret"
	user := &models.User{ID: "user-q", Username: "q", Role: "operator"}
	token, _ := GenerateToken(user, secret, 24)
	req := httptest.NewRequest("GET", "/api/v1/bins?token="+token, nil)
	rr := httptest.NewRecorder()
	JWTAuth(secret, lookupFor(user))(okHandler()).ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("query token on /bins: got %d, want 401", rr.Code)
	}
}
