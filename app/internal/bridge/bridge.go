// Package bridge connects the desktop app to the running daemon (docs/API.md).
// It has no Wails import so it builds and tests without cgo or a webview: the
// Wails side passes an Emitter and exposes the exported Service methods to the
// frontend. The app never starts the daemon or rclone.
package bridge

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/bezon/cloudferry/api"
)

// Names of the events pushed to the frontend.
const (
	EventStream = "cloudferry:event"  // data: api.Event
	EventDaemon = "cloudferry:daemon" // data: DaemonState
)

// DefaultRetry is how long to wait before reconnecting to the daemon.
const DefaultRetry = 3 * time.Second

// Emitter delivers an event to the frontend (and to the tray).
type Emitter interface {
	Emit(name string, data any)
}

// DaemonState is the data of an EventDaemon event.
type DaemonState struct {
	Up bool `json:"up"`
}

// HistoryResult is one page of history. NextBefore is 0 on the last page.
type HistoryResult struct {
	Entries    []api.HistoryEntry `json:"entries"`
	NextBefore int64              `json:"next_before"`
}

// Service is what the frontend can call: all its exported methods are bound by
// Wails, so keep everything else (Follow, fields) off it.
type Service struct {
	client *api.Client
	em     Emitter
	// Retry is how long to wait before reconnecting (default DefaultRetry).
	Retry time.Duration
	state atomic.Int32 // 0 unknown, 1 up, 2 down
}

// New returns a service that talks to the daemon socket.
func New(socketPath string, em Emitter) *Service {
	return &Service{client: &api.Client{SocketPath: socketPath}, em: em, Retry: DefaultRetry}
}

// GetStatus returns the daemon and all pairs.
func (s *Service) GetStatus() (api.Status, error) { return s.client.Status() }

// SyncNow asks for a sync of one pair.
func (s *Service) SyncNow(pair string) error { return s.client.Sync(pair) }

// SyncAll asks for a sync of every pair.
func (s *Service) SyncAll() error { return s.client.SyncAll() }

// Pause pauses a pair.
func (s *Service) Pause(pair string) (api.Pair, error) { return s.client.Pause(pair) }

// Resume resumes a pair.
func (s *Service) Resume(pair string) (api.Pair, error) { return s.client.Resume(pair) }

// PauseAll pauses every pair that is not paused yet.
func (s *Service) PauseAll() error {
	return s.eachPair(func(p api.Pair) bool { return !p.Paused }, s.client.Pause)
}

// ResumeAll resumes every paused pair.
func (s *Service) ResumeAll() error {
	return s.eachPair(func(p api.Pair) bool { return p.Paused }, s.client.Resume)
}

func (s *Service) eachPair(want func(api.Pair) bool, do func(string) (api.Pair, error)) error {
	st, err := s.client.Status()
	if err != nil {
		return err
	}
	var first error
	for _, p := range st.Pairs {
		if want(p) {
			if _, err := do(p.Name); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

// History returns one page of past activity, newest first.
func (s *Service) History(f api.HistoryFilter) (HistoryResult, error) {
	es, next, err := s.client.History(f)
	if es == nil {
		es = []api.HistoryEntry{}
	}
	return HistoryResult{Entries: es, NextBefore: next}, err
}

// Follow follows the daemon's event stream until ctx ends: every event goes to
// the Emitter as EventStream, and EventDaemon says when the daemon comes and
// goes. After a lost connection it retries every s.Retry, asking for the events
// after the last seq it saw.
func Follow(ctx context.Context, s *Service) {
	since := int64(-1) // first connect: current state, no replay
	for ctx.Err() == nil {
		if ch, err := s.client.Events(ctx, since); err == nil {
			s.setUp(true)
			for ev := range ch {
				since = ev.Seq // follow the daemon's numbering, also after it restarts
				s.em.Emit(EventStream, ev)
			}
		}
		s.setUp(false)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.Retry):
		}
	}
}

// setUp emits EventDaemon when the state changes (the first "down" too, so the
// frontend learns that nobody answers).
func (s *Service) setUp(up bool) {
	v := int32(2)
	if up {
		v = 1
	}
	if s.state.Swap(v) != v {
		s.em.Emit(EventDaemon, DaemonState{Up: up})
	}
}
