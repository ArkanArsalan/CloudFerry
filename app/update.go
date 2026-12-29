package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

// startPath is the file of the running app, "" if it cannot be told.
func startPath() string {
	p, err := os.Executable()
	if err != nil {
		log.Printf("updates are off: %v", err)
		return ""
	}
	return resolved(p)
}

// resolved follows the symlinks of p; p itself if that fails.
func resolved(p string) string {
	// EvalSymlinks would turn "" into ".".
	if r, err := filepath.EvalSymlinks(p); p != "" && err == nil {
		return r
	}
	return p
}

// currentVersion asks the program next to the app. "" (it cannot be read) turns
// updates off.
func currentVersion(ctx context.Context, run update.Runner, appPath string) string {
	if appPath == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, code, err := run(ctx, filepath.Join(filepath.Dir(appPath), "cloudferry"), "version")
	f := strings.Fields(out) // "cloudferry 1.2.0"
	if err != nil || code != 0 || len(f) == 0 {
		log.Printf("updates are off: cloudferry version: exit code %d, error %v", code, err)
		return ""
	}
	return f[len(f)-1]
}

// updateCacheDir is CloudFerry's own folder for downloads: the updater removes
// old downloads in it. "" (no cache folder) makes a download fail.
func updateCacheDir() string {
	cache, err := os.UserCacheDir()
	if err != nil {
		log.Printf("updates cannot be downloaded: %v", err)
		return ""
	}
	return filepath.Join(cache, "cloudferry-app", "update")
}

// newUpdater looks up how this copy was installed, which runs commands.
func newUpdater(ctx context.Context, appPath string, busy func() bool, changed func(update.State), relaunch func(string)) *update.Updater {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	detect, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return update.New(update.Options{
		Current: currentVersion(ctx, update.ExecRunner, appPath),
		Kind:    update.Detect(detect, appPath, resolved(home), exec.LookPath, update.ExecRunner),
		Finder:  update.Finder{Client: &http.Client{Timeout: 30 * time.Second}, URL: update.ReleasesURL},
		// No time limit: the updater stops a download that stalls.
		Client:   &http.Client{},
		CacheDir: updateCacheDir(),
		AppPath:  appPath,
		Run:      update.ExecRunner,
		Busy:     busy,
		Changed:  changed,
		Relaunch: relaunch,
	})
}

// follower is an updater that also checks on its own.
type follower interface {
	bridge.Updates
	Follow(context.Context)
}

// updaterFor gives a development copy a fake, without making the real updater.
// The fake calls updated in place of a restart.
func updaterFor(newReal func() follower, changed func(update.State), updated func()) follower {
	if devMode() {
		return newFakeUpdates(changed, updated, os.Getenv("CLOUDFERRY_APP_DEV_UPDATE") == "fail")
	}
	return newReal()
}

// followUpdates makes the updater, hands it to later and checks for releases
// until ctx ends.
func followUpdates(ctx context.Context, later *laterUpdates, svc *bridge.Service, em bridge.Emitter, appPath string, relaunch func(string)) {
	changed := func(s update.State) { em.Emit(bridge.EventUpdate, s) }
	u := updaterFor(func() follower {
		return newUpdater(ctx, appPath, func() bool { return bridge.Busy(svc) }, changed, relaunch)
	}, changed, func() { em.Emit(EventNavigate, Launch{View: "updated"}) })
	later.set(u)
	changed(u.State()) // a window that already asked only got "idle" without a version
	u.Follow(ctx)
}

// laterUpdates stands in for the updater while it is made in the background:
// the state is "idle" and only a check waits.
type laterUpdates struct {
	ready chan struct{}
	u     bridge.Updates // set before ready is closed
}

func newLaterUpdates() *laterUpdates { return &laterUpdates{ready: make(chan struct{})} }

func (l *laterUpdates) set(u bridge.Updates) {
	l.u = u
	close(l.ready)
}

func (l *laterUpdates) get() (bridge.Updates, bool) {
	select {
	case <-l.ready:
		return l.u, true
	default:
		return nil, false
	}
}

func (l *laterUpdates) State() update.State {
	if u, ok := l.get(); ok {
		return u.State()
	}
	return update.State{Phase: update.PhaseIdle}
}

func (l *laterUpdates) Check(ctx context.Context) (update.State, error) {
	select {
	case <-l.ready:
		return l.u.Check(ctx)
	case <-ctx.Done():
		return l.State(), ctx.Err()
	}
}

func (l *laterUpdates) Start() error {
	if u, ok := l.get(); ok {
		return u.Start()
	}
	return errors.New("No update is available.")
}

func (l *laterUpdates) Now() {
	if u, ok := l.get(); ok {
		u.Now()
	}
}

func (l *laterUpdates) Cancel() {
	if u, ok := l.get(); ok {
		u.Cancel()
	}
}

// quitUnlessInstalling answers the tray's Quit. A download or a wait is
// cancelled; an install is not interrupted, the update view is shown instead.
func quitUnlessInstalling(u bridge.Updates, showUpdate, quit func()) {
	u.Cancel() // does nothing once the install has started
	for tries := 0; ; tries++ {
		switch u.State().Phase {
		case update.PhaseInstalling, update.PhaseRestarting:
			showUpdate()
			return
		case update.PhaseDownloading, update.PhaseWaiting:
			// Give the updater a moment to remove the download.
			if tries < 100 {
				time.Sleep(20 * time.Millisecond)
				continue
			}
		}
		quit()
		return
	}
}

// restart replaces this process with the program at appPath and shows its
// window. The new argument list drops --background of the old start. If that
// fails, it starts the program as a process of its own, once; the caller then
// exits, which frees the single instance name long before the new copy asks.
func restart(appPath string, execve func(string, []string, []string) error, start func(*exec.Cmd) error) error {
	argv := []string{"cloudferry-app", "--view=updated"}
	err := execve(appPath, argv, os.Environ())
	if err == nil {
		return nil
	}
	log.Printf("start the new version in this process: %v", err)
	// No Stdin, Stdout or Stderr: no pipes to this process.
	if err := start(&exec.Cmd{Path: appPath, Args: argv, SysProcAttr: &syscall.SysProcAttr{Setsid: true}}); err != nil {
		return fmt.Errorf("start the new version: %w", err)
	}
	return nil
}

// fakeUpdates is the updater of a development copy: version 1.0.0 with an update
// to 9.9.9. It contacts nobody, runs nothing and does not restart: it only
// reports 9.9.9 at the end, until the next check.
type fakeUpdates struct {
	changed func(update.State)
	updated func()        // in place of the start of the new version
	step    time.Duration // 12 steps: about 6 seconds
	fail    bool

	mu     sync.Mutex
	state  update.State
	cancel context.CancelFunc // nil unless downloading or waiting
	skip   chan struct{}
}

func newFakeUpdates(changed func(update.State), updated func(), fail bool) *fakeUpdates {
	return &fakeUpdates{changed: changed, updated: updated, step: 500 * time.Millisecond, fail: fail, state: fakeAvailable()}
}

func fakeAvailable() update.State {
	return update.State{
		Phase: update.PhaseAvailable, Current: "1.0.0", Version: "9.9.9",
		// Version 9.9.9 has no page.
		PageURL: "https://github.com/ArkanArsalan/CloudFerry/releases",
	}
}

func (f *fakeUpdates) State() update.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeUpdates) Check(context.Context) (update.State, error) {
	f.mu.Lock()
	if f.state.Phase == update.PhaseIdle { // after an update: play it again
		f.state = fakeAvailable()
	}
	now := time.Now()
	f.state.CheckedAt = &now
	s := f.state
	f.mu.Unlock()
	f.changed(s)
	return s, nil
}

func (f *fakeUpdates) Follow(context.Context) {}

func (f *fakeUpdates) Start() error {
	f.mu.Lock()
	if f.state.Phase != update.PhaseAvailable && f.state.Phase != update.PhaseFailed {
		f.mu.Unlock()
		return errors.New("No update is available.")
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel, f.skip = cancel, make(chan struct{}, 1)
	f.state.Phase, f.state.Error, f.state.Done, f.state.Total = update.PhaseDownloading, "", 0, 40<<20
	s, skip, step := f.state, f.skip, f.step
	f.mu.Unlock()
	f.changed(s)
	go f.run(ctx, skip, step)
	return nil
}

func (f *fakeUpdates) Now() {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case f.skip <- struct{}{}:
	default: // no update, or already pressed
	}
}

func (f *fakeUpdates) Cancel() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancel != nil {
		f.cancel()
	}
}

func (f *fakeUpdates) change(change func(*update.State)) {
	f.mu.Lock()
	change(&f.state)
	s := f.state
	f.mu.Unlock()
	f.changed(s)
}

func (f *fakeUpdates) run(ctx context.Context, skip <-chan struct{}, step time.Duration) {
	cancelled := func() {
		f.change(func(s *update.State) { s.Phase, s.Done, s.Total, f.cancel = update.PhaseAvailable, 0, 0, nil })
	}
	for i := range 4 {
		select {
		case <-ctx.Done():
			cancelled()
			return
		case <-time.After(step):
		}
		f.change(func(s *update.State) { s.Done = s.Total * int64(i+1) / 4 })
	}
	f.change(func(s *update.State) { s.Phase = update.PhaseWaiting })
	select {
	case <-ctx.Done():
		cancelled()
		return
	case <-skip:
	case <-time.After(4 * step):
	}
	f.mu.Lock()
	if ctx.Err() != nil {
		f.mu.Unlock()
		cancelled()
		return
	}
	f.cancel()
	f.cancel, f.state.Phase = nil, update.PhaseInstalling
	s := f.state
	f.mu.Unlock()
	f.changed(s)
	time.Sleep(2 * step)
	if f.fail {
		f.change(func(s *update.State) {
			s.Phase, s.Error = update.PhaseFailed, "The new version was not installed."
		})
		return
	}
	f.change(func(s *update.State) { s.Phase = update.PhaseRestarting })
	time.Sleep(2 * step)
	// As after a real restart: the new version, and the window is told.
	f.change(func(s *update.State) {
		*s = update.State{Phase: update.PhaseIdle, Current: "9.9.9", CheckedAt: s.CheckedAt}
	})
	f.updated()
}
