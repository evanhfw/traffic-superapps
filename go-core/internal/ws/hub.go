// Package ws forwards NATS overlay messages to browser WebSockets (spec §9.2.11).
package ws

import (
	"log/slog"
	"net/http"
	"regexp"
	"sync"

	"github.com/coder/websocket"
	"github.com/nats-io/nats.go"

	"traffic/go-core/internal/metrics"
)

// sendBuffer is the per-client queue length; a client that fills it is disconnected.
const sendBuffer = 256

// The id becomes a NATS subject token, so wildcards and dots must never get through.
var cameraIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Hub holds one NATS subscription per camera that has at least one client.
type Hub struct {
	nc    *nats.Conn
	mu    sync.Mutex
	rooms map[string]*room
}

type room struct {
	sub     *nats.Subscription
	clients map[*client]struct{}
}

type client struct {
	conn *websocket.Conn
	send chan []byte
}

// NewHub returns a hub that subscribes on nc.
func NewHub(nc *nats.Conn) *Hub {
	return &Hub{nc: nc, rooms: map[string]*room{}}
}

// ServeHTTP handles "GET /ws/overlay/{id}" and blocks until the client is gone.
// The Origin header, if present, must match the Host header (library default).
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !cameraIDPattern.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has already written the response
	}
	defer conn.CloseNow()

	// CloseRead handles control frames and cancels ctx once the connection dies.
	ctx := conn.CloseRead(r.Context())
	c := &client{conn: conn, send: make(chan []byte, sendBuffer)}
	if err := h.add(id, c); err != nil {
		slog.Error("overlay subscribe failed", "camera_id", id, "error", err)
		conn.Close(websocket.StatusInternalError, "subscribe failed")
		return
	}
	defer h.remove(id, c)

	for {
		select {
		case <-ctx.Done():
			return
		case data := <-c.send:
			if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
				return
			}
		}
	}
}

func (h *Hub) add(id string, c *client) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	rm := h.rooms[id]
	if rm == nil {
		rm = &room{clients: map[*client]struct{}{}}
		sub, err := h.nc.Subscribe("overlay."+id, func(m *nats.Msg) { h.broadcast(id, rm, m.Data) })
		if err != nil {
			return err
		}
		rm.sub = sub
		h.rooms[id] = rm
	}
	rm.clients[c] = struct{}{}
	metrics.WSClients.Inc()
	return nil
}

func (h *Hub) broadcast(id string, rm *room, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range rm.clients {
		select {
		case c.send <- data:
		default:
			slog.Warn("overlay client too slow, disconnecting", "camera_id", id)
			h.removeLocked(id, c)
			// Close waits on the stuck writer, so it must not run under the lock.
			go c.conn.Close(websocket.StatusPolicyViolation, "send buffer full")
		}
	}
}

func (h *Hub) remove(id string, c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removeLocked(id, c)
}

// removeLocked is idempotent: a dropped client is removed again when its handler returns.
func (h *Hub) removeLocked(id string, c *client) {
	rm := h.rooms[id]
	if rm == nil {
		return
	}
	if _, ok := rm.clients[c]; !ok {
		return
	}
	delete(rm.clients, c)
	metrics.WSClients.Dec()
	if len(rm.clients) == 0 {
		if err := rm.sub.Unsubscribe(); err != nil {
			slog.Warn("overlay unsubscribe failed", "camera_id", id, "error", err)
		}
		delete(h.rooms, id)
	}
}
