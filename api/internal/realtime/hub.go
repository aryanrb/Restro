// Package realtime is the in-process WebSocket hub. One deployment = one process,
// so no broker is needed. Server -> client "something changed" pokes only; clients
// refetch via Connect. See proto/websocket-events.md for the catalogue.
//
// Events are per restaurant: Broadcast stamps the restaurant of its context, and
// a socket only receives its own restaurant's events.
package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/oneaccord/restro/api/internal/tenant"
)

// Event is a poke. It is marshalled to a JSON text frame: {"type","id","version"}.
// "id" is always present ("" for broadcast-only events) so clients parse one shape.
type Event struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Version int64  `json:"version,omitempty"`
	// RestaurantID is the restaurant the event belongs to (set by Broadcast from
	// its context; never sent to clients). In-process subscribers filter on it.
	RestaurantID uuid.UUID `json:"-"`
}

type client struct {
	conn       *websocket.Conn
	send       chan []byte
	restaurant uuid.UUID
}

// Hub fans events out to every connected client. A slow client is dropped rather
// than allowed to block the hub; it refetches everything when it reconnects.
type Hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
	subs    map[chan Event]struct{}
}

func NewHub() *Hub {
	return &Hub{clients: make(map[*client]struct{}), subs: make(map[chan Event]struct{})}
}

// Subscribe registers an in-process listener (tests, future server-side
// consumers). It receives every restaurant's events; filter on Event.RestaurantID. Like socket clients it never blocks the hub: an event that does not
// fit in the buffer is dropped for that listener. cancel unregisters it.
func (h *Hub) Subscribe(buffer int) (<-chan Event, func()) {
	ch := make(chan Event, buffer)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

// Broadcast delivers ev to every client of ctx's restaurant with room in its
// buffer. Clients whose buffer is full are dropped (closed), on the theory that a
// reconnect + refetch is always correct and a blocked hub never is. A context
// without a restaurant reaches no socket (only in-process subscribers).
func (h *Hub) Broadcast(ctx context.Context, ev Event) {
	ev.RestaurantID, _ = tenant.RestaurantID(ctx)
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	for c := range h.clients {
		if c.restaurant == uuid.Nil || c.restaurant != ev.RestaurantID {
			continue
		}
		select {
		case c.send <- data:
		default:
			delete(h.clients, c)
			close(c.send)
			// ponytail: drop slow consumers; close async so one stuck socket can't
			// stall the broadcast under the lock.
			go c.conn.Close(websocket.StatusPolicyViolation, "slow consumer")
		}
	}
}

func (h *Hub) add(c *client) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) remove(c *client) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
	h.mu.Unlock()
}

// ServeHTTP upgrades the request and registers the connection under the
// restaurant of the request context (tenant.WithRestaurant). It does not
// authenticate: the server mounts it behind a session check (see server.wsAuth),
// which rejects an upgrade without a valid session cookie / bearer token and puts
// the session's restaurant into the context.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // ponytail: origin checked by Caddy in deploy; tighten with OriginPatterns there
	})
	if err != nil {
		return
	}
	rid, _ := tenant.RestaurantID(r.Context())
	c := &client{conn: conn, send: make(chan []byte, 16), restaurant: rid}
	h.add(c)

	ctx := r.Context()
	go h.writeLoop(ctx, c)

	// Server -> client only: we never act on client frames. Reading just detects
	// disconnects so we can drop the client.
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			break
		}
	}
	h.remove(c)
	_ = conn.Close(websocket.StatusNormalClosure, "")
}

func (h *Hub) writeLoop(ctx context.Context, c *client) {
	for data := range c.send {
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.conn.Write(wctx, websocket.MessageText, data)
		cancel()
		if err != nil {
			return
		}
	}
}
