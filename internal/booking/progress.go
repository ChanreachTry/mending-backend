package booking

import "sync"

// progressHub is an ephemeral, in-memory pub/sub for booking image upload
// progress. Unlike notification.Hub it is never persisted — it exists purely
// so a customer's browser can watch its own in-flight booking submission
// push images to object storage, which can take real time and isn't
// observable by the browser once the multipart request body has already
// finished streaming to the server.
type progressHub struct {
	mu          sync.Mutex
	subscribers map[string][]chan int
	lastPercent map[string]int
}

func newProgressHub() *progressHub {
	return &progressHub{
		subscribers: make(map[string][]chan int),
		lastPercent: make(map[string]int),
	}
}

// Subscribe registers a channel for uploadID and returns the most recently
// published percent for it (0 if none yet), so a subscriber that connects
// slightly late still catches up instead of missing early progress.
func (h *progressHub) Subscribe(uploadID string) (ch chan int, lastPercent int, unsubscribe func()) {
	ch = make(chan int, 8)

	h.mu.Lock()
	h.subscribers[uploadID] = append(h.subscribers[uploadID], ch)
	lastPercent = h.lastPercent[uploadID]
	h.mu.Unlock()

	unsubscribe = func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		chans := h.subscribers[uploadID]
		for i, c := range chans {
			if c == ch {
				h.subscribers[uploadID] = append(chans[:i], chans[i+1:]...)
				break
			}
		}
		if len(h.subscribers[uploadID]) == 0 {
			delete(h.subscribers, uploadID)
		}
		close(ch)
	}

	return ch, lastPercent, unsubscribe
}

// Publish sends percent to every subscriber currently watching uploadID.
func (h *progressHub) Publish(uploadID string, percent int) {
	h.mu.Lock()
	h.lastPercent[uploadID] = percent
	chans := make([]chan int, len(h.subscribers[uploadID]))
	copy(chans, h.subscribers[uploadID])
	h.mu.Unlock()

	for _, ch := range chans {
		select {
		case ch <- percent:
		default:
			// Drop if the subscriber's buffer is full — it'll catch the next tick.
		}
	}
}

// Finish drops the retained last-percent value for uploadID once the
// booking request that owns it has completed, so this map doesn't grow
// unbounded. Still-open subscriber channels are left alone; the SSE handler
// closes its own on client disconnect.
func (h *progressHub) Finish(uploadID string) {
	h.mu.Lock()
	delete(h.lastPercent, uploadID)
	h.mu.Unlock()
}
