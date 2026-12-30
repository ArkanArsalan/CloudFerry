package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	debName   = "cloudferry_1.2.0_amd64.deb"
	debPath   = "/ArkanArsalan/CloudFerry/releases/download/v1.2.0/" + debName
	sumsPath  = "/ArkanArsalan/CloudFerry/releases/download/v1.2.0/SHA256SUMS"
	listPath  = "/releases"
	aptPrefix = "pkexec apt-get install -y -o DPkg::Lock::Timeout=60 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "
)

type answer struct {
	out  string
	code int
	err  error
}

// fixture is an Updater with a fake web server and a fake runner: nothing is
// sent to GitHub and no command runs.
type fixture struct {
	t        *testing.T
	u        *Updater
	cache    string
	body     []byte // the release file
	server   *httptest.Server
	handlers map[string]http.HandlerFunc

	mu       sync.Mutex
	calls    []string
	states   []State
	busy     bool
	install  answer
	reload   answer                           // systemctl daemon-reload
	restart  answer                           // systemctl restart
	version  string                           // what "cloudferry version" prints
	onRun    func(name string, args []string) // during the install command
	relaunch chan string
}

// toServer sends every request to the test server, whatever its address.
type toServer struct{ host string }

func (s toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.URL.Scheme, c.URL.Host = "http", s.host
	return http.DefaultTransport.RoundTrip(c)
}

func newFixture(t *testing.T, kind Kind) *fixture {
	t.Helper()
	f := &fixture{
		t: t, cache: filepath.Join(t.TempDir(), "cache"), body: []byte("the new package"),
		handlers: map[string]http.HandlerFunc{}, version: "cloudferry v1.2.0\n",
		relaunch: make(chan string, 10),
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		h := f.handlers[r.URL.Path]
		f.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.server.Close)
	host, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: toServer{host.Host}}
	f.publish(debName, f.body)
	f.u = New(Options{
		Current: "v1.1.0", Kind: kind, Client: client,
		Finder:   Finder{Client: client, URL: f.server.URL + listPath},
		CacheDir: f.cache, AppPath: "/usr/bin/cloudferry-app",
		Run: f.run,
		Busy: func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.busy
		},
		Changed: func(s State) {
			f.u.State() // deadlocks if a lock is held
			f.mu.Lock()
			defer f.mu.Unlock()
			f.states = append(f.states, s)
		},
		Relaunch: func(v string) { f.relaunch <- v },
	})
	f.u.poll = time.Millisecond
	return f
}

func (f *fixture) handle(path string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[path] = h
}

func content(b []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { w.Write(b) }
}

// publish makes v1.2.0 with one file and its checksum available.
func (f *fixture) publish(name string, body []byte) {
	r := rel("1.2.0")
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			r.Assets[i].Size = int64(len(body))
		}
	}
	list, err := json.Marshal([]ghRelease{r})
	if err != nil {
		f.t.Fatal(err)
	}
	f.handle(listPath, content(list))
	dl := "/ArkanArsalan/CloudFerry/releases/download/v1.2.0/"
	f.handle(dl+name, content(body))
	f.handle(sumsPath, content(fmt.Appendf(nil, "%x  other\n%x  %s\n", sha256.Sum256(nil), sha256.Sum256(body), name)))
}

func (f *fixture) run(_ context.Context, name string, args ...string) (string, int, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	f.calls = append(f.calls, line)
	onRun := f.onRun
	f.mu.Unlock()
	switch {
	case strings.HasSuffix(filepath.ToSlash(line), "/cloudferry version"):
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.version, 0, nil
	case name == "systemctl":
		f.mu.Lock()
		defer f.mu.Unlock()
		a := f.reload
		if args[1] == "restart" {
			a = f.restart
		}
		return a.out, a.code, a.err
	}
	if onRun != nil {
		onRun(name, args)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.install.out, f.install.code, f.install.err
}

func (f *fixture) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fixture) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fixture) phases() []Phase {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Phase
	for _, s := range f.states {
		if len(out) == 0 || out[len(out)-1] != s.Phase {
			out = append(out, s.Phase)
		}
	}
	return out
}

func (f *fixture) check() State {
	f.t.Helper()
	s, err := f.u.Check(context.Background())
	if err != nil {
		f.t.Fatalf("Check: %v", err)
	}
	return s
}

func (f *fixture) start() {
	f.t.Helper()
	if s := f.u.State(); s.Phase == PhaseIdle {
		f.check()
	}
	if err := f.u.Start(); err != nil {
		f.t.Fatalf("Start: %v", err)
	}
}

// waitFor waits until the listener has been told about the phase.
func (f *fixture) waitFor(p Phase) State {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		f.mu.Lock()
		if n := len(f.states); n > 0 && f.states[n-1].Phase == p {
			s := f.states[n-1]
			f.mu.Unlock()
			return s
		}
		f.mu.Unlock()
	}
	f.t.Fatalf("phase %q not reached; phases %v", p, f.phases())
	return State{}
}

func (f *fixture) waitRelaunch() string {
	f.t.Helper()
	select {
	case v := <-f.relaunch:
		return v
	case <-time.After(5 * time.Second):
		f.t.Fatalf("no relaunch; phases %v, state %+v", f.phases(), f.u.State())
		return ""
	}
}

// files lists what is left in the cache folder.
func (f *fixture) files() []string {
	f.t.Helper()
	var out []string
	err := filepath.WalkDir(f.cache, func(path string, _ fs.DirEntry, err error) error {
		if path != f.cache {
			out = append(out, path)
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return out
}

func TestCheck(t *testing.T) {
	f := newFixture(t, "deb")
	if s := f.u.State(); s.Phase != PhaseIdle || s.Current != "v1.1.0" || s.CheckedAt != nil {
		t.Errorf("new state = %+v", s)
	}
	s := f.check()
	if s.Phase != PhaseAvailable || s.Version != "1.2.0" || s.Manual || s.CheckedAt == nil ||
		s.PageURL != "https://github.com/ArkanArsalan/CloudFerry/releases/tag/v1.2.0" {
		t.Errorf("state = %+v", s)
	}
	f.waitFor(PhaseAvailable)

	f.handle(listPath, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	s, err := f.u.Check(context.Background())
	if err == nil || err.Error() != "Could not check for updates. Try again later." {
		t.Errorf("error = %v", err)
	}
	if s.Phase != PhaseAvailable || s.Version != "1.2.0" {
		t.Errorf("state after a failed check = %+v", s)
	}

	f.handle(listPath, content([]byte("[]")))
	if s := f.check(); s.Phase != PhaseIdle || s.Version != "" || s.PageURL != "" {
		t.Errorf("state with no release = %+v", s)
	}
	if err := f.u.Start(); err == nil || err.Error() != "No update is available." {
		t.Errorf("Start = %v", err)
	}
}

func TestManualOnly(t *testing.T) {
	f := newFixture(t, "")
	if s := f.check(); s.Phase != PhaseAvailable || !s.Manual {
		t.Errorf("state = %+v", s)
	}
	if err := f.u.Start(); err == nil || err.Error() != "This copy cannot be updated from the app. Use the download page." {
		t.Errorf("Start = %v", err)
	}
}

func TestSourceBuild(t *testing.T) {
	f := newFixture(t, "deb")
	f.u.o.Current = "v1.1.0-5-gabc123"
	f.handle(listPath, func(http.ResponseWriter, *http.Request) { t.Error("asked for releases") })
	_, err := f.u.Check(context.Background())
	if err == nil || err.Error() != "This copy was built from source and does not update itself." {
		t.Errorf("error = %v", err)
	}
	f.u.first = time.Hour
	f.u.Follow(context.Background()) // returns at once, or the test times out
}

// The program next to the app is missing or failed: that is not a source build.
func TestUnreadableVersion(t *testing.T) {
	f := newFixture(t, "deb")
	f.u.o.Current = ""
	f.handle(listPath, func(http.ResponseWriter, *http.Request) { t.Error("asked for releases") })
	_, err := f.u.Check(context.Background())
	if err == nil || err.Error() != "Could not read the version of the installed CloudFerry." {
		t.Errorf("error = %v", err)
	}
	f.u.first = time.Hour
	f.u.Follow(context.Background()) // returns at once, or the test times out
}

func TestFollow(t *testing.T) {
	f := newFixture(t, "deb")
	asked := make(chan struct{}, 100)
	f.handle(listPath, func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		w.WriteHeader(http.StatusInternalServerError) // silent
	})
	if f.u.first != 30*time.Second || f.u.every != 24*time.Hour {
		t.Errorf("first, every = %v, %v", f.u.first, f.u.every)
	}
	f.u.first, f.u.every = time.Millisecond, time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.u.Follow(ctx); close(done) }()
	for range 2 {
		select {
		case <-asked:
		case <-time.After(5 * time.Second):
			t.Fatal("no check")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Follow did not return")
	}
	if len(f.phases()) != 0 {
		t.Errorf("phases = %v", f.phases())
	}
}

func TestBusyWaits(t *testing.T) {
	f := newFixture(t, "deb")
	f.busy = true
	f.start()
	f.waitFor(PhaseWaiting)
	time.Sleep(20 * time.Millisecond)
	if c := f.commands(); len(c) != 0 {
		t.Fatalf("ran while busy: %v", c)
	}
	f.set(func() { f.busy = false })
	f.waitRelaunch()
	want := []Phase{PhaseAvailable, PhaseDownloading, PhaseWaiting, PhaseInstalling, PhaseRestarting}
	if got := f.phases(); !slices.Equal(got, want) {
		t.Errorf("phases = %v, want %v", got, want)
	}
}

func TestUpdateNow(t *testing.T) {
	t.Run("while waiting", func(t *testing.T) {
		f := newFixture(t, "deb")
		f.busy = true
		f.start()
		f.waitFor(PhaseWaiting)
		f.u.Now()
		f.u.Now()
		f.waitRelaunch()
	})
	t.Run("before waiting", func(t *testing.T) {
		f := newFixture(t, "deb")
		f.busy = true
		gate := make(chan struct{})
		f.handle(debPath, func(w http.ResponseWriter, r *http.Request) { <-gate; w.Write(f.body) })
		f.start()
		f.u.Now()
		close(gate)
		f.waitRelaunch()
		if slices.Contains(f.phases(), PhaseWaiting) {
			t.Errorf("phases = %v", f.phases())
		}
	})
	t.Run("before Start it does not count", func(t *testing.T) {
		f := newFixture(t, "deb")
		f.busy = true
		f.check()
		f.u.Now()
		f.start()
		f.waitFor(PhaseWaiting)
		f.u.Cancel()
		f.waitFor(PhaseAvailable)
	})
}

// A sync that starts while the password is asked for is not cut by the restart.
func TestBusyBeforeRestart(t *testing.T) {
	// becomesBusy starts work while the installer runs.
	becomesBusy := func(t *testing.T) *fixture {
		f := newFixture(t, "deb")
		f.onRun = func(string, []string) { f.set(func() { f.busy = true }) }
		return f
	}
	waits := func(t *testing.T, f *fixture) {
		t.Helper()
		f.waitFor(PhaseRestarting)
		f.u.Cancel() // does nothing: the new version is installed
		time.Sleep(20 * time.Millisecond)
		if c := f.commands(); len(c) != 2 || len(f.relaunch) != 0 || f.u.State().Phase != PhaseRestarting {
			t.Fatalf("did not wait: commands %q, state %+v", c, f.u.State())
		}
	}
	t.Run("waits", func(t *testing.T) {
		f := becomesBusy(t)
		if f.u.restartWait != 2*time.Minute {
			t.Errorf("limit = %s", f.u.restartWait)
		}
		f.start()
		waits(t, f)
		f.set(func() { f.busy = false })
		f.waitRelaunch()
		if c := f.commands(); len(c) != 4 {
			t.Errorf("commands %q", c)
		}
		want := []Phase{PhaseAvailable, PhaseDownloading, PhaseInstalling, PhaseRestarting}
		if got := f.phases(); !slices.Equal(got, want) {
			t.Errorf("phases = %v, want %v", got, want)
		}
	})
	t.Run("not for ever", func(t *testing.T) {
		f := becomesBusy(t)
		f.u.restartWait = 20 * time.Millisecond
		f.start()
		f.waitRelaunch()
	})
	t.Run("Update now during this wait", func(t *testing.T) {
		f := becomesBusy(t)
		f.start()
		waits(t, f)
		f.u.Now()
		f.waitRelaunch()
	})
	t.Run("Update now before the install", func(t *testing.T) {
		f := becomesBusy(t)
		gate := make(chan struct{})
		f.handle(debPath, func(w http.ResponseWriter, r *http.Request) { <-gate; w.Write(f.body) })
		f.start()
		f.u.Now()
		close(gate)
		f.waitRelaunch()
	})
	t.Run("no answer", func(t *testing.T) {
		f := becomesBusy(t)
		hang := make(chan struct{})
		t.Cleanup(func() { close(hang) })
		var asked atomic.Int32
		f.u.o.Busy = func() bool {
			if asked.Add(1) > 1 { // only the question after the install hangs
				<-hang
			}
			return false
		}
		f.u.busyLimit = 10 * time.Millisecond
		f.start()
		f.waitRelaunch()
	})
}

// A daemon that does not answer must not hold the update back.
func TestBusyNoAnswer(t *testing.T) {
	f := newFixture(t, "deb")
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	f.u.o.Busy = func() bool { <-hang; return true }
	f.u.busyLimit = 10 * time.Millisecond
	f.start()
	f.waitRelaunch()
}

func TestCancel(t *testing.T) {
	t.Run("while downloading", func(t *testing.T) {
		f := newFixture(t, "deb")
		f.handle(debPath, func(w http.ResponseWriter, r *http.Request) {
			w.Write(f.body[:3])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		})
		f.start()
		f.waitFor(PhaseDownloading)
		if err := f.u.Start(); err == nil || err.Error() != "An update is already running." {
			t.Errorf("second Start = %v", err)
		}
		if s := f.check(); s.Phase != PhaseDownloading {
			t.Errorf("Check during an update changed the state: %+v", s)
		}
		f.u.Cancel()
		s := f.waitFor(PhaseAvailable)
		if s.Error != "" || s.Done != 0 || s.Version != "1.2.0" {
			t.Errorf("state = %+v", s)
		}
		if len(f.commands()) != 0 || len(f.files()) != 0 {
			t.Errorf("commands %v, files %v", f.commands(), f.files())
		}
		f.handle(debPath, content(f.body))
		f.start()
		f.waitRelaunch()
	})
	t.Run("while waiting", func(t *testing.T) {
		f := newFixture(t, "deb")
		f.busy = true
		f.start()
		f.waitFor(PhaseWaiting)
		f.u.Cancel()
		f.waitFor(PhaseAvailable)
		if len(f.commands()) != 0 || len(f.files()) != 0 {
			t.Errorf("commands %v, files %v", f.commands(), f.files())
		}
	})
	t.Run("while installing does nothing", func(t *testing.T) {
		f := newFixture(t, "deb")
		entered, leave := make(chan struct{}), make(chan struct{})
		f.onRun = func(string, []string) { close(entered); <-leave }
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := f.u.Check(ctx); err != nil {
			t.Fatal(err)
		}
		f.start()
		<-entered
		f.u.Cancel()
		cancel() // the window is closed
		if s := f.check(); s.Phase != PhaseInstalling {
			t.Errorf("state = %+v", s)
		}
		if err := f.u.Start(); err == nil {
			t.Error("second Start was accepted")
		}
		close(leave)
		if v := f.waitRelaunch(); v != "1.2.0" {
			t.Errorf("relaunch %q", v)
		}
	})
}

func TestRestartAndRelaunch(t *testing.T) {
	f := newFixture(t, "deb")
	f.start()
	f.waitRelaunch()
	calls := f.commands()
	want := []string{
		filepath.Join("/usr/bin", "cloudferry") + " version",
		"systemctl --user daemon-reload",
		"systemctl --user restart cloudferry.service",
	}
	if len(calls) != 4 || !slices.Equal(calls[1:], want) {
		t.Errorf("commands = %q", calls)
	}
	if len(f.files()) != 0 {
		t.Errorf("left %v", f.files())
	}
	if s := f.u.State(); s.Phase != PhaseRestarting || s.Done != s.Total || s.Total != int64(len(f.body)) {
		t.Errorf("state = %+v", s)
	}
	if err := f.u.Start(); err == nil {
		t.Error("Start accepted while the app restarts")
	}
}

func TestRestartFails(t *testing.T) {
	failed := answer{code: 1, out: "Failed to restart"}
	for _, c := range []struct{ reload, restart answer }{
		{reload: failed},
		{restart: failed},
		{restart: answer{err: os.ErrNotExist, code: -1}},
		{reload: answer{code: 5}}, // 5 is ignored only for restart
	} {
		f := newFixture(t, "deb")
		f.reload, f.restart = c.reload, c.restart
		f.start()
		s := f.waitFor(PhaseInstalled)
		if s.Error != "CloudFerry could not restart. Log out and in again to finish." {
			t.Errorf("error = %q", s.Error)
		}
		if len(f.relaunch) != 0 {
			t.Error("relaunched")
		}
		// The new version is on the disk: it is not offered again.
		if s := f.check(); s.Phase != PhaseInstalled {
			t.Errorf("state after Check = %+v", s)
		}
		if err := f.u.Start(); err == nil {
			t.Error("Start accepted")
		}
	}
}

// Exit code 5: the unit is not installed, for example after install.sh --no-service.
func TestRestartWithoutService(t *testing.T) {
	logged := captureLog(t)
	f := newFixture(t, "deb")
	f.restart = answer{code: 5, out: "Unit cloudferry.service not found."}
	f.start()
	f.waitRelaunch()
	if !strings.Contains(logged.String(), "Unit cloudferry.service not found.") {
		t.Errorf("log = %q", logged.String())
	}
}

// captureLog must be read only after the update has reported its end.
func captureLog(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	old := log.Writer()
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(old) })
	return &b
}

func TestOldDownloadFoldersRemoved(t *testing.T) {
	f := newFixture(t, "deb")
	outside := t.TempDir()
	keep := []string{
		filepath.Join(f.cache, "update-file"),
		filepath.Join(f.cache, "updates", "a"),
		filepath.Join(f.cache, "other", "update-1", "a"),
		filepath.Join(outside, "a"),
	}
	old := filepath.Join(f.cache, "update-123", "a")
	for _, p := range append(keep, old) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(f.cache, "update-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.waitRelaunch()
	for _, p := range append(keep, link) {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("removed: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Dir(old)); !os.IsNotExist(err) {
		t.Errorf("old download folder kept: %v", err)
	}
}

func TestFileChangedWhileWaiting(t *testing.T) {
	f := newFixture(t, "deb")
	f.busy = true
	f.start()
	f.waitFor(PhaseWaiting)
	var changed bool
	for _, p := range f.files() {
		if filepath.Base(p) == debName {
			changed = os.WriteFile(p, []byte("something else!"), 0o644) == nil
		}
	}
	if !changed {
		t.Fatalf("no file to change in %v", f.files())
	}
	f.set(func() { f.busy = false })
	if s := f.waitFor(PhaseFailed); s.Error != "The download is damaged. Try again." {
		t.Errorf("error = %q", s.Error)
	}
	if len(f.commands()) != 0 || len(f.files()) != 0 {
		t.Errorf("commands %q, files %v", f.commands(), f.files())
	}
}

func TestFailedKeptByCheck(t *testing.T) {
	f := newFixture(t, "deb")
	f.install = answer{code: 126}
	f.version = "cloudferry v1.1.0"
	f.start()
	failed := f.waitFor(PhaseFailed)
	if s := f.check(); s.Phase != PhaseFailed || s.Error != failed.Error {
		t.Errorf("state after Check = %+v", s)
	}
	f.set(func() { f.install, f.version = answer{}, "cloudferry 1.2.0" })
	f.start()
	if s := f.u.State(); s.Error != "" {
		t.Errorf("old error kept: %+v", s)
	}
	f.waitRelaunch()
}
