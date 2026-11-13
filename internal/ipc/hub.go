package ipc

import (
	"encoding/json"
	"sync"
	"time"
)

// Hub limits.
const (
	HubSize   = 1000 // events kept for replay
	subBuffer = 256  // events a live subscriber may lag behind before it is dropped
)

// Event is one line of the event stream (docs/API.md). Data is the kind's JSON.
type Event struct {
	Seq  int64           `json:"seq"`
	Time time.Time       `json:"time"`
	Pair string          `json:"pair"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

// Hub is the in-memory event hub: it numbers events, keeps the last HubSize
// for replay and fans out to live subscribers. Publish never blocks: a
// subscriber that falls subBuffer events behind is dropped (its channel is
// closed) and has to reconnect with ?since=.
type Hub struct {
	mu   sync.Mutex
	seq  int64
	ring [HubSize]Event // event n lives at ring[(n-1)%HubSize]
	subs map[chan Event]struct{}
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{subs: map[chan Event]struct{}{}} }

// Publish assigns the next sequence number and the time, stores the event and
// delivers it to the live subscribers. data is encoded as JSON once.
func (h *Hub) Publish(pair, kind string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		raw = []byte("null")
	}
	ev := Event{Time: time.Now().UTC(), Pair: pair, Kind: kind, Data: raw}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	ev.Seq = h.seq
	h.ring[(h.seq-1)%HubSize] = ev
	for ch := range h.subs {
		select {
		case ch <- ev:
		default: // too slow: drop it, never wait
			delete(h.subs, ch)
			close(ch)
		}
	}
}

// Seq is the sequence number of the latest event (0 if none yet).
func (h *Hub) Seq() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

// Subscribe registers a live subscriber and, in the same step, returns the
// buffered events with Seq > since (none if since < 0). live is closed when
// the subscriber is dropped or cancel is called; cancel is safe to repeat.
func (h *Hub) Subscribe(since int64) (replay []Event, live <-chan Event, cancel func()) {
	ch := make(chan Event, subBuffer)
	h.mu.Lock()
	if since >= 0 {
		for n := max(since+1, h.seq-HubSize+1); n <= h.seq; n++ {
			replay = append(replay, h.ring[(n-1)%HubSize])
		}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return replay, ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
	}
}
