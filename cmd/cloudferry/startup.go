package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// Start at login (FR-42, D-066): the choice is <state>/startup.json; the
// daemon makes systemd match it, but only when it runs as the service itself.
// A change of the switch also sets the tray icon at login (FR-47); a daemon
// start never does, so a change in the desktop's own settings stays.

const startupFile = "startup.json"

type startupChoice struct {
	StartAtLogin *bool `json:"start_at_login"`
}

type startupSwitch struct {
	mu   sync.Mutex // one save-and-apply at a time
	path string
	svc  serviceOps // nil: this platform has no service
	log  *slog.Logger
}

func newStartupSwitch(stateDir string, log *slog.Logger) *startupSwitch {
	svc, err := newService()
	if err != nil {
		svc = nil
	}
	return &startupSwitch{path: filepath.Join(stateDir, startupFile), svc: svc, log: log}
}

// choice is the saved value; no file or a broken file means on.
func (s *startupSwitch) choice() bool {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	var c startupChoice
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil || c.StartAtLogin == nil {
		s.log.Warn("the start-at-login file is broken; using on", "file", s.path, "error", fmt.Sprint(err))
		return true
	}
	return *c.StartAtLogin
}

func (s *startupSwitch) managed() bool { return s.svc != nil && s.svc.Managed() }

// apply makes systemd match the saved choice. The caller holds mu.
func (s *startupSwitch) apply() error {
	if !s.managed() {
		return nil
	}
	return s.svc.SetEnabled(s.choice())
}

func (s *startupSwitch) applySaved() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.apply()
}

// view is the API answer. The caller holds mu.
func (s *startupSwitch) view() api.Startup {
	v := api.Startup{StartAtLogin: s.choice()}
	if !s.managed() {
		v.Note = unmanagedNote
		return v
	}
	v.Managed = true
	on, err := s.svc.IsEnabled()
	v.Enabled = on
	switch {
	case err != nil:
		v.Note = "Could not check the service: " + err.Error()
	case on && !v.StartAtLogin:
		v.Note = "The system still starts CloudFerry " + textAtLogin
	case !on && v.StartAtLogin:
		v.Note = "The system does not start CloudFerry " + textAtLogin
	}
	return v
}

func (s *startupSwitch) get() api.Startup {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view()
}

func saveStartup(path string, on bool) error {
	b, err := json.Marshal(startupChoice{StartAtLogin: &on})
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'))
}

// set saves the choice, then applies it. A failure to apply is not an error:
// the choice is saved and the failure is in the note.
func (s *startupSwitch) set(on bool) (api.Startup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := saveStartup(s.path, on); err != nil {
		return api.Startup{}, fmt.Errorf("cannot save the start-at-login choice: %w", err)
	}
	var failed []string
	if err := s.apply(); err != nil {
		s.log.Warn("cannot set start at login", "error", err.Error())
		failed = append(failed, "Could not change the service: "+err.Error())
	}
	if s.managed() {
		if err := s.svc.SetTrayAutostart(on); err != nil {
			s.log.Warn("cannot set the tray icon at login", "error", err.Error())
			failed = append(failed, "Could not change the tray icon "+textAtLogin+": "+err.Error())
		}
	}
	v := s.view()
	if len(failed) > 0 {
		v.Note = strings.Join(failed, "; ")
	}
	return v, nil
}

// resetStartup puts the choice back to on ("service install"): the saved value
// and the tray icon at login.
func resetStartup(svc serviceOps, stderr io.Writer) {
	env, _, err := platformEnv()
	if err == nil {
		err = os.Remove(filepath.Join(env.Dirs.State, startupFile))
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "cloudferry service install: warning: cannot reset the start-at-login setting: %v\n", err)
	}
	if err := svc.SetTrayAutostart(true); err != nil {
		fmt.Fprintf(stderr, "cloudferry service install: warning: cannot switch on the tray icon %s: %v\n", textAtLogin, err)
	}
}

// Startup answers GET /v1/startup.
func (b *daemonBackend) Startup() api.Startup { return b.startup.get() }

// SetStartup answers PUT /v1/startup.
func (b *daemonBackend) SetStartup(on bool) (api.Startup, error) { return b.startup.set(on) }
