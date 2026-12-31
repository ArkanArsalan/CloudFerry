// Package bridge connects the desktop app to the running daemon (docs/API.md).
// It has no Wails import so it builds and tests without cgo or a webview: the
// Wails side passes an Emitter and exposes the exported Service methods to the
// frontend. The app never starts rclone; it starts the daemon only through
// EnsureDaemon.
package bridge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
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
	// open hands a folder, file or https URL to the desktop (openTarget).
	open    func(target string) error
	pickers Pickers // nil: no dialogs (tests)
	updates Updates
	// busyWait limits how long Busy waits for the answers about the pairs.
	busyWait time.Duration
	now      func() time.Time // for the tests

	page sync.Once // logs that the window's page runs

	mu      sync.Mutex
	signIns map[string]*signIn   // by pair
	listing map[string]*question // the open folder list of a pair
}

// New returns a service that talks to the daemon socket.
func New(socketPath string, em Emitter) *Service {
	return &Service{client: &api.Client{SocketPath: socketPath}, em: em, Retry: DefaultRetry, open: openTarget, busyWait: defaultBusyWait,
		now: time.Now, signIns: map[string]*signIn{}, listing: map[string]*question{}}
}

// Platform is the system the app runs on, "linux" or "windows".
func (s *Service) Platform() string { return runtime.GOOS }

// pageRuns is in app.log once the window's page runs: only the page calls
// GetStatus.
const pageRuns = "the window's page runs"

// GetStatus returns the daemon and all pairs.
func (s *Service) GetStatus() (api.Status, error) {
	s.page.Do(func() { log.Print(pageRuns) })
	return s.client.Status()
}

// SyncNow asks for a sync of one pair.
func (s *Service) SyncNow(pair string) error { return s.client.Sync(pair) }

// SyncAll asks for a sync of every pair.
func (s *Service) SyncAll() error { return s.client.SyncAll() }

// Pause pauses a pair.
func (s *Service) Pause(pair string) (api.Pair, error) { return s.client.Pause(pair) }

// Resume resumes a pair.
func (s *Service) Resume(pair string) (api.Pair, error) { return s.client.Resume(pair) }

// ConfirmDeletes allows ONE forced sync after a delete-guard stop. The daemon
// answers 409 unless the pair is guard-stopped; its message reaches the user as is.
func (s *Service) ConfirmDeletes(pair string) error { return s.client.ConfirmDeletes(pair) }

// PauseAll pauses every pair that is not paused yet.
func (s *Service) PauseAll() error {
	return s.eachPair(func(p api.Pair) bool { return !p.Paused }, s.client.Pause)
}

// ResumeAll resumes every paused pair.
func (s *Service) ResumeAll() error {
	return s.eachPair(func(p api.Pair) bool { return p.Paused && !p.SignedOut }, s.client.Resume) // a signed-out pair needs a sign-in, not a resume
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

// GetConfig returns the effective configuration (read-only).
func (s *Service) GetConfig() (api.Config, error) { return s.client.Config() }

// GetConflicts lists the conflict copies that still exist (all pairs if pair is "").
func (s *Service) GetConflicts(pair string) ([]api.Conflict, error) {
	cs, err := s.client.Conflicts(pair)
	if cs == nil {
		cs = []api.Conflict{}
	}
	return cs, err
}

// ResolveConflict keeps one version of a conflict; the other goes to the CloudFerry trash.
func (s *Service) ResolveConflict(r api.ResolveRequest) error { return s.client.ResolveConflict(r) }

// GetTrash lists the files in the CloudFerry trash (all pairs if pair is "").
func (s *Service) GetTrash(pair string) ([]api.TrashItem, error) {
	items, err := s.client.Trash(pair)
	if items == nil {
		items = []api.TrashItem{}
	}
	return items, err
}

// RestoreTrash puts one trashed file back and returns where it went.
func (s *Service) RestoreTrash(pair, runID, path string) (string, error) {
	return s.client.RestoreTrash(pair, runID, path)
}

// ProjectURL is the only address OpenProjectPage opens.
const ProjectURL = "https://github.com/ArkanArsalan/CloudFerry"

// OpenProjectPage opens CloudFerry's GitHub page in the browser (About).
func (s *Service) OpenProjectPage() error { return s.open(ProjectURL) }

// OpenGoogleKeyGuide opens rclone's guide for making one's own Google key.
func (s *Service) OpenGoogleKeyGuide() error { return s.open(api.GoogleKeyGuideURL) }

// DefaultFolder is the suggested local folder of the first-run flow: ~/Fedora Link.
func (s *Service) DefaultFolder() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Fedora Link")
}

// AddPair adds a folder (first-run step 1); it starts unlinked.
func (s *Service) AddPair(r api.AddPairRequest) (api.Pair, error) { return s.client.AddPair(r) }

// LoginStart begins the iCloud sign-in. The password goes straight to the
// daemon (the 0600 socket) and is kept nowhere in the app.
func (s *Service) LoginStart(pair string, r api.LoginStartRequest) (api.LoginStep, error) {
	e := s.openSignIn(pair, true)
	step, err := s.client.LoginStart(pair, r)
	s.signInStep(pair, e, stillOpen(step, err, false))
	return step, err
}

// LoginCancel stops the browser sign-in of a pair.
func (s *Service) LoginCancel(pair string) (api.Pair, error) {
	s.closeSignIn(pair) // the user has left the sign-in, whatever the answer is
	return s.client.LoginCancel(pair)
}

// authURLRe is the only address OpenAuthURL opens: rclone's local sign-in page.
var authURLRe = regexp.MustCompile(`^http://127\.0\.0\.1:53682/auth\?state=[A-Za-z0-9_-]+$`)

// OpenAuthURL opens the local sign-in page of a browser sign-in.
func (s *Service) OpenAuthURL(url string) error {
	if !authURLRe.MatchString(url) {
		return errors.New("that is not the sign-in page")
	}
	return s.open(url)
}

// SwitchProvider signs the pair out and makes it use another cloud; nothing is deleted.
func (s *Service) SwitchProvider(pair, provider string) (api.Pair, error) {
	p, err := s.client.SwitchProvider(pair, provider)
	s.closeSignInUnless(pair, err)
	return p, err
}

// SetProviderKey saves the user's own Google key (both empty removes it) and
// signs the pair out if it changed; nothing is deleted.
func (s *Service) SetProviderKey(pair, clientID, clientSecret string) (api.Pair, error) {
	p, err := s.client.SetProviderKey(pair, clientID, clientSecret)
	s.closeSignInUnless(pair, err)
	return p, err
}

// LoginContinue answers the question of the previous sign-in step.
func (s *Service) LoginContinue(pair string, r api.LoginContinueRequest) (api.LoginStep, error) {
	e := s.openSignIn(pair, false)
	step, err := s.client.LoginContinue(pair, r)
	// "browser" is the State of a browser sign-in (docs/API.md).
	s.signInStep(pair, e, stillOpen(step, err, r.State != "browser"))
	return step, err
}

// SignOut removes the saved iCloud sign-in of a pair and pauses it. Nothing is
// deleted: files, folder choices, trash and history stay (D-053).
func (s *Service) SignOut(pair string) (api.Pair, error) {
	p, err := s.client.SignOut(pair)
	s.closeSignInUnless(pair, err)
	return p, err
}

// LinkPreview shows what the first link would do.
func (s *Service) LinkPreview(pair string) (api.LinkPreview, error) {
	return s.client.LinkPreview(pair)
}

// LinkApply links the pair, with the token of the preview the user saw.
func (s *Service) LinkApply(pair, token string) (api.Pair, error) {
	return s.client.LinkApply(pair, token)
}

// Folders lists the pair's top-level folders and its mode (whole or units).
func (s *Service) Folders(pair string) (api.FolderList, error) {
	l, err := s.client.Folders(pair)
	if l.Folders == nil {
		l.Folders = []api.FolderInfo{}
	}
	return l, err
}

// FoldersEnable turns a whole-mode pair into folder mode; the folders in off stay off.
func (s *Service) FoldersEnable(pair string, off []string) (api.FoldersEnableResult, error) {
	return s.client.FoldersEnable(pair, off)
}

// FoldersDisable turns a folder-mode pair back into a whole pair; the folders
// in includeOff (every off or new folder) become part of the whole sync.
func (s *Service) FoldersDisable(pair string, includeOff []string) (api.FoldersDisableResult, error) {
	return s.client.FoldersDisable(pair, includeOff)
}

// FolderPreview shows what switching a folder on would do.
func (s *Service) FolderPreview(pair, folder string) (api.LinkPreview, error) {
	return s.client.FolderPreview(pair, folder)
}

// FolderApply switches a folder on, with the token of the preview the user saw.
func (s *Service) FolderApply(pair, folder, token string) (api.Pair, error) {
	return s.client.FolderApply(pair, folder, token)
}

// FolderOff switches a folder off; the cloud is never touched.
func (s *Service) FolderOff(pair, folder string, removeLocal bool) (api.FolderOffResult, error) {
	return s.client.FolderOff(pair, folder, removeLocal)
}

// CloudList lists one folder of the pair's whole iCloud Drive (path is relative to its top, "" = the
// top), read-only (D-056).
func (s *Service) CloudList(pair, path string) (api.CloudListing, error) {
	l, err := s.client.CloudList(pair, path)
	if l.Entries == nil {
		l.Entries = []api.CloudEntry{}
	}
	return l, err
}

// HomeFolders lists the folders of the user's home folder that can be synced (D-046).
func (s *Service) HomeFolders(pair string) (api.HomeFolderList, error) {
	l, err := s.client.HomeFolders(pair)
	if l.Folders == nil {
		l.Folders = []api.HomeFolderInfo{}
	}
	return l, err
}

// HomeFolderPreview shows what switching a home folder on would do.
func (s *Service) HomeFolderPreview(pair, folder string) (api.LinkPreview, error) {
	return s.client.HomeFolderPreview(pair, folder)
}

// HomeFolderApply queues the first link of a home folder, with the token of the preview the user saw, and
// returns at once; the link runs in the daemon (see HomeFolders for its state and progress).
func (s *Service) HomeFolderApply(pair, folder, token string) (api.Pair, error) {
	return s.client.HomeFolderApply(pair, folder, token)
}

// HomeFolderCancel drops a queued first link or stops the running one; nothing is deleted.
func (s *Service) HomeFolderCancel(pair, folder string) (api.Pair, error) {
	return s.client.HomeFolderCancel(pair, folder)
}

// HomeFolderCheck queues the background check of a home folder (D-049); mode is "full" or "quick".
// The result shows up in HomeFolders as state "checked"; Start is HomeFolderApply with Check.Result.Token.
func (s *Service) HomeFolderCheck(pair, folder, mode string) (api.Pair, error) {
	return s.client.HomeFolderCheck(pair, folder, mode)
}

// HomeFilesCheck queues the background check of the files directly in the home folder (D-049).
func (s *Service) HomeFilesCheck(pair, mode string) (api.Pair, error) {
	return s.client.HomeFilesCheck(pair, mode)
}

// HomeFolderOff stops syncing a home folder; neither side is touched.
func (s *Service) HomeFolderOff(pair, folder string) (api.FolderOffResult, error) {
	return s.client.HomeFolderOff(pair, folder)
}

// CloudFolderRename renames the pair's iCloud folder in the cloud (D-054). It fails with the
// error code rename_unsupported when the cloud cannot rename a folder in one step.
func (s *Service) CloudFolderRename(pair, name string) (api.Pair, error) {
	return s.client.CloudFolderRename(pair, name)
}

// CloudFolderSwitch makes the pair use another iCloud folder (D-054); the old folder is left untouched.
func (s *Service) CloudFolderSwitch(pair, name string) (api.Pair, error) {
	return s.client.CloudFolderSwitch(pair, name)
}

// HomeFilesPreview shows what syncing the files directly in the home folder would do (D-048).
func (s *Service) HomeFilesPreview(pair string) (api.LinkPreview, error) {
	return s.client.HomeFilesPreview(pair)
}

// HomeFilesApply starts syncing the files directly in the home folder, with the token of the preview the user saw.
func (s *Service) HomeFilesApply(pair, token string) (api.Pair, error) {
	return s.client.HomeFilesApply(pair, token)
}

// HomeFilesCancel drops the queued first link of the files directly in the home folder or stops the running one.
func (s *Service) HomeFilesCancel(pair string) (api.Pair, error) {
	return s.client.HomeFilesCancel(pair)
}

// HomeFilesOff stops syncing the files directly in the home folder; neither side is touched.
func (s *Service) HomeFilesOff(pair string) (api.FolderOffResult, error) {
	return s.client.HomeFilesOff(pair)
}

// OpenFolder opens the pair's local folder in the file manager. The path comes
// from the daemon and must be an existing directory.
func (s *Service) OpenFolder(pair string) error {
	p, err := s.client.Pair(pair)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(p.Local) {
		return fmt.Errorf("the folder %q is not an absolute path", p.Local)
	}
	if fi, err := os.Stat(p.Local); err != nil || !fi.IsDir() {
		return fmt.Errorf("the folder %s does not exist", p.Local)
	}
	return s.open(p.Local)
}

// OpenInCloud opens the pair's web page of the cloud (https only).
func (s *Service) OpenInCloud(pair string) error {
	p, err := s.client.Pair(pair)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(p.WebURL, "https://") {
		return errors.New("this folder has no web page to open")
	}
	return s.open(p.WebURL)
}

// OpenConfigFile opens the config file in the default editor.
func (s *Service) OpenConfigFile() error {
	cfg, err := s.client.Config()
	if err != nil {
		return err
	}
	if fi, err := os.Stat(cfg.ConfigPath); !filepath.IsAbs(cfg.ConfigPath) || err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("the config file %q cannot be opened", cfg.ConfigPath)
	}
	return s.open(cfg.ConfigPath)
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
