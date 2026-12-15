package services

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
	"github.com/ifauze/visiobin/internal/middleware"
)

// originAllowed reports whether a WebSocket Origin header may connect:
// non-browser clients (no Origin) and configured origins are allowed.
// Configuration matches on scheme+hostname, ignoring port, because the
// shared ALLOWED_ORIGINS entries do not consistently carry ports
// (e.g. "http://10.33.69.25" vs a dashboard served on :3000).
func originAllowed(origin string, allowed []string) bool {
	if origin == "" {
		return true
	}
	if strings.Contains(origin, "localhost") || strings.Contains(origin, "127.0.0.1") || strings.Contains(origin, "[::1]") {
		return true
	}
	want, err := url.Parse(origin)
	if err != nil {
		return false
	}
	for _, entry := range allowed {
		have, err := url.Parse(strings.TrimSpace(entry))
		if err == nil && have.Scheme == want.Scheme && have.Hostname() == want.Hostname() {
			return true
		}
	}
	return false
}

type Client struct {
	conn   *websocket.Conn
	send   chan []byte
	userID string
	role   string
}

type directMessage struct {
	message    interface{}
	recipients map[string]bool
}

type Broadcaster struct {
	clients        map[*Client]bool
	broadcast      chan interface{}
	direct         chan directMessage
	register       chan *Client
	unregister     chan *Client
	mu             sync.Mutex
	jwtSecret      string
	allowedOrigins []string
}

func NewBroadcaster() *Broadcaster {
	return &Broadcaster{
		clients:    make(map[*Client]bool),
		broadcast:  make(chan interface{}),
		direct:     make(chan directMessage),
		register:   make(chan *Client),
		unregister: make(chan *Client),
	}
}

// SetJWTSecret configures the JWT secret for WebSocket authentication
func (b *Broadcaster) SetJWTSecret(secret string) {
	b.jwtSecret = secret
}

// SetAllowedOrigins configures which browser Origin headers may connect
// via WebSocket (see originAllowed).
func (b *Broadcaster) SetAllowedOrigins(origins []string) {
	b.allowedOrigins = origins
}

func (b *Broadcaster) Run() {
	for {
		select {
		case client := <-b.register:
			b.mu.Lock()
			b.clients[client] = true
			b.mu.Unlock()
			log.Printf("WS: Client connected (user=%s, role=%s)", client.userID, client.role)

		case client := <-b.unregister:
			b.mu.Lock()
			if _, ok := b.clients[client]; ok {
				delete(b.clients, client)
				close(client.send)
			}
			b.mu.Unlock()
			log.Println("WS: Client disconnected")

		case message := <-b.broadcast:
			b.deliver(message, nil)

		case dm := <-b.direct:
			b.deliver(dm.message, dm.recipients)
		}
	}
}

// deliver sends message to every connected client, or only to recipients
// when non-nil (keyed by user ID). Must be called from Run's goroutine.
func (b *Broadcaster) deliver(message interface{}, recipients map[string]bool) {
	msgBytes, err := json.Marshal(message)
	if err != nil {
		log.Printf("WS: Error marshaling broadcast message: %v", err)
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	for client := range b.clients {
		if recipients != nil && !recipients[client.userID] {
			continue
		}
		select {
		case client.send <- msgBytes:
		default:
			close(client.send)
			delete(b.clients, client)
		}
	}
}

func (b *Broadcaster) Broadcast(message interface{}) {
	b.broadcast <- message
}

// BroadcastToUsers sends message only to connected clients whose user ID is
// listed (used for private chat; callers include the sender so they see echo).
func (b *Broadcaster) BroadcastToUsers(message interface{}, userIDs ...string) {
	recipients := make(map[string]bool, len(userIDs))
	for _, id := range userIDs {
		if id != "" {
			recipients[id] = true
		}
	}
	b.direct <- directMessage{message: message, recipients: recipients}
}

// authenticateWS validates the ?token= access token. It fails closed: no
// token, an invalid/expired token, a refresh token (which carries no
// user_id/role claims), or an unconfigured server secret are all rejected.
func authenticateWS(r *http.Request, secret string) (userID, role string, ok bool) {
	if secret == "" {
		return "", "", false
	}
	tokenString := r.URL.Query().Get("token")
	if tokenString == "" {
		return "", "", false
	}

	claims := &middleware.JWTClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrSignatureInvalid
		}
		return []byte(secret), nil
	})
	if err != nil || !token.Valid || claims.UserID == "" || claims.Role == "" {
		return "", "", false
	}
	return claims.UserID, claims.Role, true
}

func (b *Broadcaster) ServeWS(w http.ResponseWriter, r *http.Request) {
	// Authenticate WebSocket connection via token query param.
	// Unauthenticated connections are rejected, never downgraded to guest:
	// every connected client receives chat/telemetry events.
	userID, role, ok := authenticateWS(r, b.jwtSecret)
	if !ok {
		log.Printf("WS: Rejected unauthenticated connection from %s", r.RemoteAddr)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			return originAllowed(r.Header.Get("Origin"), b.allowedOrigins)
		},
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WS: Upgrade error: %v", err)
		return
	}

	client := &Client{
		conn:   conn,
		send:   make(chan []byte, 256),
		userID: userID,
		role:   role,
	}
	b.register <- client

	go client.writePump()
	go client.readPump(b)
}

func (c *Client) readPump(b *Broadcaster) {
	defer func() {
		b.unregister <- c
		c.conn.Close()
	}()

	// Set read deadline and pong handler for connection health
	c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	// Client frames are read only for liveness (pong/deadline handling).
	// Chat must go through the authenticated REST endpoint so it is sender-
	// stamped and persisted; relaying raw client frames here would let any
	// connected client inject unattributed messages into every dashboard.
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			break
		}
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()

	for {
		select {
		case message, ok := <-c.send:
			if !ok {
				c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			w, err := c.conn.NextWriter(websocket.TextMessage)
			if err != nil {
				return
			}
			w.Write(message)

			if err := w.Close(); err != nil {
				return
			}
		case <-ticker.C:
			// Send ping to check client is still alive
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
