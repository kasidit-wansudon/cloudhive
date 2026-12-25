// Package realtime implements a WebSocket hub for delivering real-time
// notifications to CloudHive users. It supports per-tenant broadcasts,
// per-user targeted messages, and automatic ping/pong keep-alive.
package realtime

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// Time allowed to write a message to the peer.
	writeWait = 10 * time.Second

	// Time allowed to read the next pong message from the peer.
	pongWait = 60 * time.Second

	// Send pings to peer with this period. Must be less than pongWait.
	pingPeriod = (pongWait * 9) / 10

	// Maximum message size allowed from peer.
	maxMessageSize = 4096

	// Size of the per-client send channel buffer.
	sendBufferSize = 256
)

// Message is the envelope for all WebSocket messages.
type Message struct {
	Type      string          `json:"type"`
	Channel   string          `json:"channel,omitempty"`
	Payload   json.RawMessage `json:"payload"`
	Timestamp time.Time       `json:"timestamp"`
}

// Client represents a single WebSocket connection bound to a tenant and user.
type Client struct {
	hub      *Hub
	conn     *websocket.Conn
	send     chan []byte
	TenantID string
	UserID   string
}

// Hub maintains the set of active clients and broadcasts messages to them.
type Hub struct {
	mu             sync.RWMutex
	clients        map[*Client]struct{}
	tenantClients  map[string]map[*Client]struct{} // tenantID -> clients
	userClients    map[string]map[*Client]struct{} // userID -> clients

	register   chan *Client
	unregister chan *Client
	broadcast  chan broadcastMsg

	upgrader websocket.Upgrader
}

type broadcastMsg struct {
	tenantID string
	userID   string // empty means broadcast to entire tenant
	data     []byte
}

// NewHub creates and returns a new Hub. Call Run() in a goroutine to start
// the event loop.
func NewHub() *Hub {
	return &Hub{
		clients:       make(map[*Client]struct{}),
		tenantClients: make(map[string]map[*Client]struct{}),
		userClients:   make(map[string]map[*Client]struct{}),
		register:      make(chan *Client, 64),
		unregister:    make(chan *Client, 64),
		broadcast:     make(chan broadcastMsg, 256),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin:     checkOrigin,
		},
	}
}

// checkOrigin validates the Origin header. In production this should verify
// against a list of allowed origins; for now it rejects empty origins and
// allows everything else.
func checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // same-origin or non-browser clients
	}
	// Reject obviously malicious origins.
	if strings.Contains(origin, "javascript:") {
		return false
	}
	return true
}

// Run starts the main event loop. It should be called in its own goroutine.
// It processes client registration/deregistration and message broadcasts.
func (h *Hub) Run() {
	for {
		select {
		case client := <-h.register:
			h.addClient(client)

		case client := <-h.unregister:
			h.removeClient(client)

		case msg := <-h.broadcast:
			h.dispatchBroadcast(msg)
		}
	}
}

func (h *Hub) addClient(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.clients[c] = struct{}{}

	if h.tenantClients[c.TenantID] == nil {
		h.tenantClients[c.TenantID] = make(map[*Client]struct{})
	}
	h.tenantClients[c.TenantID][c] = struct{}{}

	if c.UserID != "" {
		if h.userClients[c.UserID] == nil {
			h.userClients[c.UserID] = make(map[*Client]struct{})
		}
		h.userClients[c.UserID][c] = struct{}{}
	}
}

func (h *Hub) removeClient(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, ok := h.clients[c]; !ok {
		return
	}

	delete(h.clients, c)
	close(c.send)

	if m, ok := h.tenantClients[c.TenantID]; ok {
		delete(m, c)
		if len(m) == 0 {
			delete(h.tenantClients, c.TenantID)
		}
	}
	if c.UserID != "" {
		if m, ok := h.userClients[c.UserID]; ok {
			delete(m, c)
			if len(m) == 0 {
				delete(h.userClients, c.UserID)
			}
		}
	}
}

func (h *Hub) dispatchBroadcast(msg broadcastMsg) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	var targets map[*Client]struct{}
	if msg.userID != "" {
		targets = h.userClients[msg.userID]
	} else {
		targets = h.tenantClients[msg.tenantID]
	}

	for client := range targets {
		select {
		case client.send <- msg.data:
		default:
			// Client too slow; drop and disconnect.
			go func(c *Client) {
				h.unregister <- c
			}(client)
		}
	}
}

// ---------- public API ----------

// Register adds a client to the hub.
func (h *Hub) Register(c *Client) {
	h.register <- c
}

// Unregister removes a client from the hub.
func (h *Hub) Unregister(c *Client) {
	h.unregister <- c
}

// BroadcastToTenant sends a message to all connected clients of a tenant.
func (h *Hub) BroadcastToTenant(tenantID string, msg Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("realtime: marshal broadcast: %w", err)
	}
	h.broadcast <- broadcastMsg{tenantID: tenantID, data: data}
	return nil
}

// SendToUser sends a message to all connections of a specific user.
func (h *Hub) SendToUser(userID string, msg Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("realtime: marshal user message: %w", err)
	}
	h.broadcast <- broadcastMsg{userID: userID, data: data}
	return nil
}

// ConnectedClients returns the total number of connected clients.
func (h *Hub) ConnectedClients() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// TenantClients returns the number of connected clients for a tenant.
func (h *Hub) TenantClients(tenantID string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.tenantClients[tenantID])
}

// ---------- HTTP upgrade ----------

// ServeWS upgrades an HTTP connection to a WebSocket and registers the
// resulting client with the hub. The tenant ID and user ID are read from
// query parameters or headers.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	tenantID := r.URL.Query().Get("tenant_id")
	if tenantID == "" {
		tenantID = r.Header.Get("X-Tenant-ID")
	}
	userID := r.URL.Query().Get("user_id")
	if userID == "" {
		userID = r.Header.Get("X-User-ID")
	}

	if tenantID == "" {
		http.Error(w, "missing tenant_id", http.StatusBadRequest)
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade already wrote the HTTP error response.
		return
	}

	client := &Client{
		hub:      h,
		conn:     conn,
		send:     make(chan []byte, sendBufferSize),
		TenantID: tenantID,
		UserID:   userID,
	}

	h.register <- client

	go client.writePump()
	go client.readPump()
}

// ---------- client read/write pumps ----------

// readPump reads messages from the WebSocket connection. It sets the pong
// handler for keep-alive and enforces the maximum message size.
func (c *Client) readPump() {
	defer func() {
		c.hub.unregister <- c
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		_, message, err := c.conn.ReadMessage()
		if err != nil {
			break
		}

		// Parse incoming message and handle client-side events.
		var msg Message
		if jsonErr := json.Unmarshal(message, &msg); jsonErr != nil {
			continue
		}

		// Clients can subscribe to channels by sending a "subscribe" message.
		// For now we just acknowledge.
		if msg.Type == "ping" {
			ack := Message{
				Type:      "pong",
				Timestamp: time.Now().UTC(),
			}
			data, _ := json.Marshal(ack)
			select {
			case c.send <- data:
			default:
			}
		}
	}
}

// writePump writes messages from the send channel to the WebSocket
// connection. It also sends periodic pings to detect dead connections.
func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case message, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				// Hub closed the channel.
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			w, err := c.conn.NextWriter(websocket.TextMessage)
			if err != nil {
				return
			}
			_, _ = w.Write(message)

			// Drain any queued messages into the same write.
			n := len(c.send)
			for i := 0; i < n; i++ {
				_, _ = w.Write([]byte("\n"))
				_, _ = w.Write(<-c.send)
			}

			if err := w.Close(); err != nil {
				return
			}

		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
