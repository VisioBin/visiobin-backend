package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ifauze/visiobin/internal/middleware"
	"github.com/ifauze/visiobin/internal/models"
)

const wsTestSecret = "test-secret-for-websocket-auth"

func TestAuthenticateWSRejectsMissingInvalidAndRefreshTokens(t *testing.T) {
	secret := wsTestSecret
	user := &models.User{ID: "user-1", Username: "u1", Role: "guest"}
	validToken, err := middleware.GenerateToken(user, secret, 24)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	refreshToken, err := middleware.GenerateRefreshToken(user.ID, secret)
	if err != nil {
		t.Fatalf("GenerateRefreshToken: %v", err)
	}

	tests := []struct {
		name   string
		url    string
		secret string
		wantOK bool
	}{
		{"no token", "/ws", secret, false},
		{"garbage token", "/ws?token=not-a-jwt", secret, false},
		{"refresh token is not an access token", "/ws?token=" + refreshToken, secret, false},
		{"wrong secret", "/ws?token=" + validToken, "another-secret-123456789", false},
		{"empty server secret fails closed", "/ws?token=" + validToken, "", false},
		{"valid access token", "/ws?token=" + validToken, secret, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.url, nil)
			userID, role, ok := authenticateWS(req, tt.secret)
			if ok != tt.wantOK {
				t.Fatalf("authenticateWS(%q) ok=%v, want %v (userID=%q role=%q)", tt.url, ok, tt.wantOK, userID, role)
			}
			if tt.wantOK && (userID != "user-1" || role != "guest") {
				t.Errorf("authenticateWS valid token = (%q,%q), want (user-1,guest)", userID, role)
			}
		})
	}
}

func TestBroadcastToUsersOnlyDeliversToRecipients(t *testing.T) {
	b := NewBroadcaster()
	go b.Run()

	newClient := func(userID string) *Client {
		c := &Client{userID: userID, role: "operator", send: make(chan []byte, 4)}
		b.register <- c
		return c
	}
	alice := newClient("alice")
	bob := newClient("bob")
	carol := newClient("carol")

	b.BroadcastToUsers(map[string]string{"event": "chat_message"}, "alice", "carol")

	for name, c := range map[string]*Client{"alice": alice, "carol": carol} {
		select {
		case <-c.send:
		case <-time.After(2 * time.Second):
			t.Errorf("recipient %s did not receive targeted broadcast", name)
		}
	}
	select {
	case msg := <-bob.send:
		t.Errorf("non-recipient bob received targeted broadcast: %s", msg)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestServeWSRejectsUnauthenticatedHandshake(t *testing.T) {
	b := NewBroadcaster()
	b.SetJWTSecret(wsTestSecret)
	go b.Run()
	srv := httptest.NewServer(http.HandlerFunc(b.ServeWS))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	// No token: handshake must be rejected with 401, not downgraded to guest.
	if _, resp, err := websocket.DefaultDialer.Dial(wsURL, nil); err == nil {
		t.Fatal("dial without token succeeded, want 401 rejection")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("dial without token: resp=%v err=%v, want 401", resp, err)
	}

	// Valid access token: handshake succeeds.
	user := &models.User{ID: "user-1", Username: "u1", Role: "operator"}
	token, err := middleware.GenerateToken(user, wsTestSecret, 24)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL+"?token="+token, nil)
	if err != nil {
		t.Fatalf("dial with valid token failed: %v", err)
	}
	conn.Close()
}

func TestOriginAllowed(t *testing.T) {
	allowed := []string{"http://localhost:3000", "http://10.33.69.25"}
	tests := []struct {
		name   string
		origin string
		want   bool
	}{
		{"no origin header (non-browser client)", "", true},
		{"configured localhost origin", "http://localhost:3000", true},
		{"localhost any port (dev)", "http://localhost:5173", true},
		{"127.0.0.1 dev", "http://127.0.0.1:3000", true},
		{"configured LAN host with any port", "http://10.33.69.25:3000", true},
		{"evil origin", "https://evil.example.com", false},
		{"unconfigured LAN host", "http://192.168.1.50:3000", false},
		{"scheme mismatch on configured host", "https://10.33.69.25:3000", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := originAllowed(tt.origin, allowed); got != tt.want {
				t.Errorf("originAllowed(%q) = %v, want %v", tt.origin, got, tt.want)
			}
		})
	}
}
