package bridge

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

// EventUpdate is pushed to the frontend (and the tray) when the update state
// changes; data: update.State.
const EventUpdate = "cloudferry:update"

// defaultBusyWait and the 5 s limit of the status request stay below the limit
// of the updater, which takes a later answer for "nothing runs".
const defaultBusyWait = 4 * time.Second

// Updates is what the Service needs of the updater; *update.Updater is one.
type Updates interface {
	State() update.State
	Check(context.Context) (update.State, error)
	Start() error
	Now()
	Cancel()
}

// UseUpdates gives the service its updater. Like UsePickers it is not a method,
// so that it is not bound to the frontend.
func UseUpdates(s *Service, u Updates) { s.updates = u }

// UpdateState returns where an update stands.
func (s *Service) UpdateState() update.State { return s.updates.State() }

// CheckUpdate looks for a newer release now.
func (s *Service) CheckUpdate() (update.State, error) {
	return s.updates.Check(context.Background())
}

// StartUpdate downloads and installs the available release in the background.
func (s *Service) StartUpdate() error { return s.updates.Start() }

// UpdateNow stops waiting for running work.
func (s *Service) UpdateNow() { s.updates.Now() }

// CancelUpdate stops the update while it downloads or waits.
func (s *Service) CancelUpdate() { s.updates.Cancel() }

// releasePageRe is the only kind of address OpenUpdatePage opens: a release, or
// the list of all of them (a development copy).
var releasePageRe = regexp.MustCompile(`^https://github\.com/ArkanArsalan/CloudFerry/releases(/tag/[A-Za-z0-9._-]+)?$`)

// OpenUpdatePage opens the page of the newer release in the browser.
func (s *Service) OpenUpdatePage() error {
	page := s.updates.State().PageURL
	if !releasePageRe.MatchString(page) {
		return errors.New("there is no release page to open")
	}
	return s.open(page)
}

// Busy reports whether work runs that a restart would stop: a sync, a check, a
// first sync, a transfer of the Cloud tab or a sign-in. No answer counts as not
// busy. That includes the folder list of a pair, which can ask the cloud: if it
// takes longer than busyWait, a check or first sync in it is not seen, unless
// the pair's own state says that it syncs.
func Busy(s *Service) bool {
	st, err := s.client.Status()
	if err != nil {
		return false
	}
	if s.signingIn() {
		return true
	}
	var asks []func() bool
	for _, p := range st.Pairs {
		if p.State == "syncing" {
			return true
		}
		// In this order: the folder list is slow, and Busy is asked every 2 s.
		asks = append(asks, func() bool { return s.transferring(p.Name) || s.checking(p.Name) })
	}
	// Buffered: a late answer must not leave its goroutine blocked.
	answers := make(chan bool, len(asks))
	for _, ask := range asks {
		go func() { answers <- ask() }()
	}
	late := time.After(s.busyWait)
	for range asks {
		select {
		case busy := <-answers:
			if busy {
				return true
			}
		case <-late:
			return false
		}
	}
	return false
}

func (s *Service) transferring(pair string) bool {
	jobs, err := s.client.CloudJobs(pair)
	if err != nil {
		return false
	}
	for _, j := range jobs {
		if j.State == api.JobQueued || j.State == api.JobRunning {
			return true
		}
	}
	return false
}

// question is an open folder list of a pair; busy is set before done is closed.
type question struct {
	done chan struct{}
	busy bool
}

// checking reports a folder, or the files directly in the home folder, that is
// being checked or linked for the first time. While an older question about the
// pair is open it waits for that one, so that polls do not pile up requests; its
// "no" may be out of date by then, so it asks once more.
func (s *Service) checking(pair string) bool {
	q, older := s.askFolders(pair)
	<-q.done
	if older && !q.busy {
		q, _ = s.askFolders(pair)
		<-q.done
	}
	return q.busy
}

// askFolders returns the open question about the pair, or sends one. older
// reports that it was sent before this call.
func (s *Service) askFolders(pair string) (q *question, older bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if q := s.listing[pair]; q != nil {
		return q, true
	}
	q = &question{done: make(chan struct{})}
	s.listing[pair] = q
	go func() {
		q.busy = s.foldersRun(pair)
		s.mu.Lock()
		delete(s.listing, pair)
		s.mu.Unlock()
		close(q.done)
	}()
	return q, false
}

func (s *Service) foldersRun(pair string) bool {
	l, err := s.client.HomeFolders(pair)
	if err != nil {
		return false
	}
	runs := func(state string) bool { return state == "checking" || state == "linking" }
	for _, f := range l.Folders {
		if runs(f.State) {
			return true
		}
	}
	return l.RootFiles != nil && runs(l.RootFiles.State)
}
