package bridge

import (
	"errors"
	"net"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// A restart would cut an open sign-in, so Busy counts it. The daemon's API has
// no state for one: the app tracks those it made itself. A sign-in started from
// the terminal is not seen.

// signInExpiry: an abandoned sign-in must not hold up an update for ever.
const signInExpiry = 10 * time.Minute

type signIn struct{ last time.Time } // of the latest step, sent or answered

// openSignIn is called before a step is sent. fresh replaces the pair's
// sign-in, so that a late answer to the old one changes nothing.
func (s *Service) openSignIn(pair string, fresh bool) *signIn {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.signIns[pair]
	if e == nil || fresh {
		e = &signIn{}
		s.signIns[pair] = e
	}
	e.last = s.now()
	return e
}

// signInStep records the answer to a step of e.
func (s *Service) signInStep(pair string, e *signIn, open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.signIns[pair] != e: // cancelled or replaced meanwhile
	case open:
		e.last = s.now()
	default:
		delete(s.signIns, pair)
	}
}

func (s *Service) closeSignIn(pair string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.signIns, pair)
}

// closeSignInUnless closes it after a change that ends the pair's sign-in; a
// refused change left everything as it was.
func (s *Service) closeSignInUnless(pair string, err error) {
	if err == nil {
		s.closeSignIn(pair)
	}
}

func (s *Service) signingIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.signIns {
		if s.now().Sub(e.last) < signInExpiry {
			return true
		}
	}
	return false
}

// stillOpen reports whether the sign-in goes on after this answer. canRetry: an
// error that the user can correct leaves the sign-in where it was (the code of
// the Apple ID flow); any other failed step, and every failed browser sign-in,
// has ended it.
func stillOpen(step api.LoginStep, err error, canRetry bool) bool {
	var timeout net.Error
	switch {
	case err == nil:
		return !step.Done
	case errors.As(err, &timeout) && timeout.Timeout():
		return true // the daemon may still be at it
	}
	return canRetry && (errors.Is(err, api.ErrBadRequest) || errors.Is(err, api.ErrKeyringLocked))
}
