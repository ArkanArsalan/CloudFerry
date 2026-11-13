package ipc

import (
	"errors"
	"fmt"
	"time"
)

// Pair states as written in Pair.State (docs/API.md).
const (
	StatePaused = "paused"
)

// Pair is one sync pair as the API shows it. JSON names are pinned by docs/API.md.
// TODO(B2): fill WebURL and AuthHelp (provider specific).
type Pair struct {
	Name        string     `json:"name"`
	Local       string     `json:"local"`
	Remote      string     `json:"remote"`
	Provider    string     `json:"provider"`
	Linked      bool       `json:"linked"`
	Paused      bool       `json:"paused"`
	State       string     `json:"state"`
	Reason      string     `json:"reason"`
	Outcome     string     `json:"outcome"`
	LastSync    *time.Time `json:"last_sync"`
	LastAttempt *time.Time `json:"last_attempt"`
	NextRetry   *time.Time `json:"next_retry"`
	Pending     int        `json:"pending"`
	Conflicts   []string   `json:"conflicts"`
	WouldDelete []string   `json:"would_delete"`
	Skipped     []string   `json:"skipped"`
	Unreadable  []string   `json:"unreadable"`
	WebURL      string     `json:"web_url"`
	AuthHelp    string     `json:"auth_help"`
}

// normalize makes nil lists encode as [] instead of null.
func (p *Pair) normalize() {
	for _, l := range []*[]string{&p.Conflicts, &p.WouldDelete, &p.Skipped, &p.Unreadable} {
		if *l == nil {
			*l = []string{}
		}
	}
}

// Health is the answer of GET /v1/health.
type Health struct {
	Version string `json:"version"`
	PID     int    `json:"pid"`
}

// DaemonInfo is the "daemon" part of Status.
type DaemonInfo struct {
	Version string    `json:"version"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// Status is the answer of GET /v1/status.
type Status struct {
	Daemon DaemonInfo `json:"daemon"`
	Pairs  []Pair     `json:"pairs"`
}

// Error is the body of every non-2xx answer.
type Error struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody is {"code": ..., "message": ...}.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error codes.
const (
	CodeNotFound    = "not_found"
	CodeBadRequest  = "bad_request"
	CodeConflict    = "conflict"
	CodeUnavailable = "unavailable"
	CodeInternal    = "internal"
)

// Sentinel errors a Backend returns (wrapped with %w and a plain-English
// message); the server maps them to API codes.
var (
	ErrNotFound   = errors.New("not found")
	ErrConflict   = errors.New("conflict")
	ErrBadRequest = errors.New("bad request")
	// ErrNoDaemon is returned by Client when nobody answers on the socket.
	ErrNoDaemon = errors.New("cloudferry is not running")
)

// APIError is an error answer seen by the Client. errors.Is matches it with
// the sentinel of its code.
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s (HTTP %d)", e.Code, e.HTTPStatus)
	}
	return e.Message
}

// Is lets errors.Is(err, ErrNotFound) work on a client error.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrNotFound:
		return e.Code == CodeNotFound
	case ErrConflict:
		return e.Code == CodeConflict
	case ErrBadRequest:
		return e.Code == CodeBadRequest
	}
	return false
}
