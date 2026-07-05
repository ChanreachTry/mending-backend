package notification

import (
	"sync"

	"github.com/google/uuid"
)

type Event struct {
	ID       string `json:"id"`
	Role     string `json:"role"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Metadata []byte `json:"metadata,omitempty"`
}

type Hub struct {
	mu          sync.RWMutex
	subscribers map[uuid.UUID][]chan Event
}

func NewHub() *Hub {
	return &Hub{
		subscribers: make(map[uuid.UUID][]chan Event),
	}
}

// Subscribe registers a channel for a user and returns an unsubscribe function.
func (h *Hub) Subscribe(userID uuid.UUID) (chan Event, func()) {
	ch := make(chan Event, 16)

	h.mu.Lock()
	h.subscribers[userID] = append(h.subscribers[userID], ch)
	h.mu.Unlock()

	unsubscribe := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		chans := h.subscribers[userID]
		for i, c := range chans {
			if c == ch {
				h.subscribers[userID] = append(chans[:i], chans[i+1:]...)
				break
			}
		}
		if len(h.subscribers[userID]) == 0 {
			delete(h.subscribers, userID)
		}
		close(ch)
	}

	return ch, unsubscribe
}

// Publish sends an event to all active SSE connections for a user.
func (h *Hub) Publish(userID uuid.UUID, event Event) {
	h.mu.RLock()
	chans := make([]chan Event, len(h.subscribers[userID]))
	copy(chans, h.subscribers[userID])
	h.mu.RUnlock()

	for _, ch := range chans {
		select {
		case ch <- event:
		default:
			// drop if the client buffer is full
		}
	}
}
