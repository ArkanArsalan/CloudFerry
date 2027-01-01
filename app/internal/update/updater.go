package update

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"
)

// Phase is where an update stands.
type Phase string

const (
	PhaseIdle        Phase = "idle"
	PhaseAvailable   Phase = "available"
	PhaseDownloading Phase = "downloading"
	PhaseWaiting     Phase = "waiting"
	PhaseInstalling  Phase = "installing"
	PhaseRestarting  Phase = "restarting"
	PhaseFailed      Phase = "failed"
	PhaseInstalled   Phase = "installed" // installed, but the restart did not work
)

// State is what the app shows about updates. Error is a sentence for the user.
type State struct {
	Phase     Phase      `json:"phase"`
	Current   string     `json:"current"`
	Version   string     `json:"version"`
	PageURL   string     `json:"page_url"`
	Manual    bool       `json:"manual"` // only the download page can help
	Done      int64      `json:"done"`
	Total     int64      `json:"total"`
	Error     string     `json:"error"`
	Partial   bool       `json:"partial"` // failed, but a part of the new version is installed
	CheckedAt *time.Time `json:"checked_at"`
}

// Options are what an Updater works with.
type Options struct {
	Current string // version of this copy
	Kind    Kind
	Finder  Finder
	Client  *http.Client // for the downloads
	// CacheDir is CloudFerry's own cache folder: the download folder is made in
	// here, and "update-*" folders that are left in it are removed.
	CacheDir string
	AppPath  string // the running app; "cloudferry" is next to it
	Run      Runner
	Busy     func() bool // whether work is running that a restart would stop
	Changed  func(State)
	// Relaunch: the new version is installed, start the app again. On Windows the
	// setup runs and starts the app itself: only end it.
	Relaunch func(version string)
	// Launch starts the Windows setup and returns when it really runs. nil: the
	// real one.
	Launch func(name string, args ...string) (ended <-chan error, err error)
}

// Updater finds, downloads and installs a newer release. It is safe for use
// from any goroutine.
type Updater struct {
	o Options

	// Fields so that the tests can shorten them.
	first, every, poll, stall, busyLimit time.Duration
	restartWait                          time.Duration // for running work, after the install
	maxFile, maxUnpacked                 int64

	mu         sync.Mutex
	state      State
	release    *Release
	running    bool
	cancel     context.CancelFunc // nil once the install has started
	skip       chan struct{}      // closed by "Update now"; one per run
	queue      []State            // states that Changed has not seen yet
	delivering bool

	setupEnded <-chan error // of the run that started the Windows setup
}

// New returns an Updater in phase "idle".
func New(o Options) *Updater {
	if o.Launch == nil {
		o.Launch = launchSetup
	}
	u := &Updater{
		o:     o,
		first: 30 * time.Second, every: 24 * time.Hour,
		poll: 2 * time.Second, stall: time.Minute, busyLimit: 10 * time.Second,
		restartWait: 2 * time.Minute,
		maxFile:     200 << 20, maxUnpacked: 500 << 20,
		state: State{Phase: PhaseIdle, Current: o.Current},
	}
	if o.Kind == kindInno && o.CacheDir != "" {
		u.afterSetup()
	}
	return u
}

// State returns the current state.
func (u *Updater) State() State {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

// publish is called with u.mu held and releases it. One caller at a time
// delivers the queue, so that Changed gets the states in order and without a lock.
func (u *Updater) publish() {
	u.queue = append(u.queue, u.state)
	if u.delivering {
		u.mu.Unlock()
		return
	}
	u.delivering = true
	for len(u.queue) > 0 {
		s := u.queue[0]
		u.queue = u.queue[1:]
		u.mu.Unlock()
		u.o.Changed(s)
		u.mu.Lock()
	}
	u.delivering = false
	u.mu.Unlock()
}

func (u *Updater) change(f func(*State)) {
	u.mu.Lock()
	f(&u.state)
	u.publish()
}

// Check asks for a newer release now. The error is a sentence for the user.
// During an update it changes nothing.
func (u *Updater) Check(ctx context.Context) (State, error) {
	if u.o.Current == "" { // the program next to the app is missing or failed
		return u.State(), errors.New("Could not read the version of the installed CloudFerry.")
	}
	current, ok := ParseVersion(u.o.Current)
	if !ok {
		return u.State(), errors.New("This copy was built from source and does not update itself.")
	}
	if s, running := u.snapshot(); running {
		return s, nil
	}
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	rel, err := u.o.Finder.Newer(ctx, current, u.o.Kind)
	if err != nil {
		log.Printf("check for updates: %v", err)
		return u.State(), errors.New("Could not check for updates. Try again later.")
	}
	u.mu.Lock()
	// An installed version that waits for a restart must not be offered again.
	if u.running || u.state.Phase == PhaseInstalled {
		defer u.mu.Unlock()
		return u.state, nil
	}
	now := time.Now()
	next := State{Phase: PhaseIdle, Current: u.o.Current, CheckedAt: &now}
	if rel != nil {
		next.Phase, next.Version, next.PageURL = PhaseAvailable, rel.Version.String(), rel.PageURL
		next.Manual = u.o.Kind == ""
		// The message of a failed update stays until the user acts.
		if u.state.Phase == PhaseFailed && u.state.Version == next.Version {
			next.Phase, next.Error, next.Partial = PhaseFailed, u.state.Error, u.state.Partial
		}
	}
	u.release, u.state = rel, next
	u.publish()
	return next, nil
}

func (u *Updater) snapshot() (State, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state, u.running
}

// Follow checks shortly after the start and then once a day, until ctx ends.
// A failed check is only logged.
func (u *Updater) Follow(ctx context.Context) {
	if _, ok := ParseVersion(u.o.Current); !ok {
		return
	}
	for wait := u.first; ; wait = u.every {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		_, _ = u.Check(ctx) // already logged
	}
}

// Start installs the available release in the background.
func (u *Updater) Start() error {
	u.mu.Lock()
	switch {
	case u.running:
		u.mu.Unlock()
		return errors.New("An update is already running.")
	case u.release == nil || (u.state.Phase != PhaseAvailable && u.state.Phase != PhaseFailed):
		u.mu.Unlock()
		return errors.New("No update is available.")
	case u.state.Manual:
		u.mu.Unlock()
		return errors.New("This copy cannot be updated from the app. Use the download page.")
	}
	// Not the context of a window or a request: closing it must not stop an install.
	ctx, cancel := context.WithCancel(context.Background())
	u.running, u.cancel, u.skip = true, cancel, make(chan struct{})
	u.state.Phase, u.state.Error, u.state.Partial = PhaseDownloading, "", false
	u.state.Done, u.state.Total = 0, u.release.Size
	go u.run(ctx, cancel, *u.release, u.skip)
	u.publish()
	return nil
}

// Now stops waiting for running work, also the wait before the restart.
func (u *Updater) Now() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.skip == nil {
		return
	}
	select {
	case <-u.skip: // already pressed
	default:
		close(u.skip)
	}
}

// Cancel stops the update while it downloads or waits.
func (u *Updater) Cancel() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cancel != nil {
		u.cancel()
	}
}

func (u *Updater) run(ctx context.Context, cancel context.CancelFunc, rel Release, skip <-chan struct{}) {
	defer cancel()
	err := u.fetchAndInstall(ctx, rel, skip)
	switch {
	case ctx.Err() != nil: // only Cancel ends ctx, and only before the install
		u.finish(PhaseAvailable, "")
	case err != nil:
		log.Printf("update to %s: %v", rel.Version, err)
		u.finish(PhaseFailed, reason(err))
	case u.o.Kind == kindInno:
		u.handOver(rel.Version.String(), u.setupEnded)
	default:
		u.restart(rel.Version.String(), skip)
	}
}

func (u *Updater) finish(p Phase, message string) {
	u.mu.Lock()
	u.running, u.cancel = false, nil
	u.state.Phase, u.state.Error = p, message
	u.state.Partial = message == partlyInstalled
	if p == PhaseAvailable {
		u.state.Done, u.state.Total = 0, 0
	}
	u.publish()
}

// fetchAndInstall removes the download folder before it returns, unless the
// Windows setup now runs from it: the next start removes it.
func (u *Updater) fetchAndInstall(ctx context.Context, rel Release, skip <-chan struct{}) error {
	dir, err := u.downloadDir()
	if err != nil {
		return failure{cannotSave, err}
	}
	running := false
	defer func() {
		if !running {
			os.RemoveAll(dir)
		}
	}()
	file, sum, err := u.download(ctx, rel, dir)
	if err != nil {
		return err
	}
	waiting := func() { u.change(func(s *State) { s.Phase = PhaseWaiting }) }
	if err := u.waitUntilFree(ctx, skip, waiting); err != nil {
		return err
	}
	// From here Cancel does nothing; a Cancel that came first still counts.
	u.mu.Lock()
	if err := ctx.Err(); err != nil {
		u.mu.Unlock()
		return err
	}
	u.cancel = nil
	u.state.Phase = PhaseInstalling
	u.publish()
	err = u.install(dir, file, sum, rel)
	running = err == nil && u.o.Kind == kindInno
	return err
}

// waitUntilFree returns when no work is running, or the user does not want to
// wait. waiting is called once, before the first wait.
func (u *Updater) waitUntilFree(ctx context.Context, skip <-chan struct{}, waiting func()) error {
	for told := false; ; {
		select {
		case <-skip:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if !u.busy() {
			return nil
		}
		if !told {
			told = true
			waiting()
		}
		select {
		case <-skip:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(u.poll):
		}
	}
}

// busy asks whether work is running. No answer in time counts as not busy.
func (u *Updater) busy() bool {
	answer := make(chan bool, 1)
	go func() { answer <- u.o.Busy() }()
	select {
	case b := <-answer:
		return b
	case <-time.After(u.busyLimit):
		return false
	}
}

// failure is an error with the sentence that the user sees.
type failure struct {
	reason string
	cause  error
}

func (f failure) Error() string { return fmt.Sprintf("%s (%v)", f.reason, f.cause) }

func reason(err error) string {
	var f failure
	if errors.As(err, &f) {
		return f.reason
	}
	return "The update failed. Try again."
}
