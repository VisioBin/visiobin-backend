package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/ifauze/visiobin/internal/models"
	"github.com/jackc/pgx/v5"
)

type contextKey string

const UserContextKey contextKey = "user_claims"

type JWTClaims struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

func GenerateToken(user *models.User, secret string, expiryHours int) (string, error) {
	claims := JWTClaims{
		UserID:   user.ID,
		Username: user.Username,
		Role:     user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Duration(expiryHours) * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "visiobin-api",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// GenerateRefreshToken creates a long-lived refresh token (7 days)
func GenerateRefreshToken(userID, secret string) (string, error) {
	claims := jwt.RegisteredClaims{
		Subject:   userID,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(7 * 24 * time.Hour)),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
		Issuer:    "visiobin-refresh",
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// ValidateRefreshToken checks if a refresh token is valid and returns the user ID
func ValidateRefreshToken(tokenString, secret string) (string, error) {
	claims := &jwt.RegisteredClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrSignatureInvalid
		}
		return []byte(secret), nil
	})

	if err != nil || !token.Valid {
		return "", err
	}
	if claims.Issuer != "visiobin-refresh" {
		return "", jwt.ErrTokenInvalidIssuer
	}
	return claims.Subject, nil
}

// UserLookup resolves a user by ID for revocation checks. The concrete
// *repository.UserRepository satisfies it.
type UserLookup interface {
	GetByID(ctx context.Context, id string) (*models.User, error)
}

// exportPath is the only route that may authenticate via ?token= (browser
// downloads cannot set an Authorization header). Everywhere else a token in
// the URL leaks into proxy/browser logs for no benefit.
const exportPath = "/api/v1/classifications/export"

// JWTAuth verifies an access token and authorizes against CURRENT user
// state: the token must be an access token (issuer visiobin-api, non-empty
// user/role) and — except for synthetic guest sessions, which have no DB
// row — the user must still exist, with role taken from the DB. That makes
// deletion/demotion effective immediately instead of at token expiry.
func JWTAuth(secret string, users UserLookup) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenString := ""
			authHeader := r.Header.Get("Authorization")
			if authHeader != "" {
				parts := strings.SplitN(authHeader, " ", 2)
				if len(parts) == 2 && strings.ToLower(parts[0]) == "bearer" {
					tokenString = parts[1]
				}
			}

			if tokenString == "" && r.URL.Path == exportPath {
				tokenString = r.URL.Query().Get("token")
			}

			if tokenString == "" {
				writeJSON(w, http.StatusUnauthorized, models.APIResponse{
					Success: false,
					Message: "Authorization required",
				})
				return
			}
			claims := &JWTClaims{}

			token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
				if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
					return nil, jwt.ErrSignatureInvalid
				}
				return []byte(secret), nil
			})

			if err != nil || !token.Valid || claims.Issuer != "visiobin-api" || claims.UserID == "" || claims.Role == "" {
				writeJSON(w, http.StatusUnauthorized, models.APIResponse{
					Success: false,
					Message: "Invalid or expired token",
				})
				return
			}

			if !isSyntheticGuest(claims) {
				if users == nil {
					writeJSON(w, http.StatusUnauthorized, models.APIResponse{
						Success: false,
						Message: "Invalid or expired token",
					})
					return
				}
				dbUser, err := users.GetByID(r.Context(), claims.UserID)
				if err != nil {
					status := http.StatusServiceUnavailable
					message := "Authentication service unavailable"
					if errors.Is(err, pgx.ErrNoRows) {
						status = http.StatusUnauthorized
						message = "Invalid or expired token"
					}
					writeJSON(w, status, models.APIResponse{Success: false, Message: message})
					return
				}
				claims.Role = dbUser.Role
				claims.Username = dbUser.Username
			}

			ctx := context.WithValue(r.Context(), UserContextKey, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// isSyntheticGuest reports whether claims describe an ephemeral guest-login
// session (see handlers.GuestLogin), which intentionally has no users row.
func isSyntheticGuest(claims *JWTClaims) bool {
	return claims.Role == "guest" && strings.HasPrefix(claims.UserID, "guest-")
}

func RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, ok := r.Context().Value(UserContextKey).(*JWTClaims)
			if !ok {
				writeJSON(w, http.StatusUnauthorized, models.APIResponse{
					Success: false,
					Message: "Unauthorized",
				})
				return
			}

			for _, role := range roles {
				if claims.Role == role {
					next.ServeHTTP(w, r)
					return
				}
			}

			writeJSON(w, http.StatusForbidden, models.APIResponse{
				Success: false,
				Message: "Insufficient permissions",
			})
		})
	}
}

func GetUserClaims(r *http.Request) *JWTClaims {
	claims, _ := r.Context().Value(UserContextKey).(*JWTClaims)
	return claims
}
