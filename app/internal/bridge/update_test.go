package bridge

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

// daemonAnswers serves the given JSON values by path; a path without one is 404.
// The value hang never answers.
func daemonAnswers(t *testing.T, answers map[string]any) *Service {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch a := answers[r.URL.Path]; a {
		case nil:
			http.NotFound(w, r)
		case hang:
			<-stop
		default:
			json.NewEncoder(w).Encode(a)
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { close(stop); srv.Close() })
	return New(sock, &rec{})
}

const hang = "hang"

func TestBusy(t *testing.T) {
	pairs := func(state string) api.Status {
		return api.Status{Pairs: []api.Pair{{Name: "a", State: "idle"}, {Name: "b", State: state}}}
	}
	folders := func(state, rootState string) api.HomeFolderList {
		l := api.HomeFolderList{Folders: []api.HomeFolderInfo{{Name: "Documents", State: "on"}, {Name: "Music", State: state}}}
		if rootState != "" {
			l.RootFiles = &api.HomeRootFiles{State: rootState}
		}
		return l
	}
	job := func(state string) []api.CloudJob { return []api.CloudJob{{State: "done"}, {State: state}} }

	cases := map[string]struct {
		answers map[string]any
		want    bool
	}{
		"nothing runs":     {map[string]any{"/v1/status": pairs("idle")}, false},
		"a pair syncs":     {map[string]any{"/v1/status": pairs("syncing")}, true},
		"changes wait":     {map[string]any{"/v1/status": pairs("pending")}, false},
		"paused":           {map[string]any{"/v1/status": pairs("paused")}, false},
		"retry delay":      {map[string]any{"/v1/status": pairs("backoff")}, false},
		"stopped":          {map[string]any{"/v1/status": pairs("blocked")}, false},
		"error":            {map[string]any{"/v1/status": pairs("error")}, false},
		"job running":      {map[string]any{"/v1/status": pairs("idle"), "/v1/pairs/b/cloud/jobs": job("running")}, true},
		"job queued":       {map[string]any{"/v1/status": pairs("idle"), "/v1/pairs/b/cloud/jobs": job("queued")}, true},
		"job failed":       {map[string]any{"/v1/status": pairs("idle"), "/v1/pairs/b/cloud/jobs": job("failed")}, false},
		"folder checked":   {map[string]any{"/v1/status": pairs("idle"), "/v1/pairs/b/home-folders": folders("checked", "on")}, false},
		"folder checking":  {map[string]any{"/v1/status": pairs("idle"), "/v1/pairs/a/home-folders": folders("checking", "")}, true},
		"folder linking":   {map[string]any{"/v1/status": pairs("paused"), "/v1/pairs/b/home-folders": folders("linking", "")}, true},
		"root files check": {map[string]any{"/v1/status": pairs("idle"), "/v1/pairs/b/home-folders": folders("off", "checking")}, true},
		"root files link":  {map[string]any{"/v1/status": pairs("idle"), "/v1/pairs/b/home-folders": folders("off", "linking")}, true},
		"status broken":    {map[string]any{}, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Busy(daemonAnswers(t, c.answers)); got != c.want {
				t.Errorf("Busy = %v, want %v", got, c.want)
			}
		})
	}
}

func TestBusyWithoutDaemon(t *testing.T) {
	if Busy(New(filepath.Join(t.TempDir(), "none.sock"), &rec{})) {
		t.Error("Busy = true without a daemon")
	}
}

// One answer that does not come (a slow cloud listing) does not hold up the others.
func TestBusyAnswersInTime(t *testing.T) {
	answers := map[string]any{
		"/v1/status":               api.Status{Pairs: []api.Pair{{Name: "a", State: "idle"}}},
		"/v1/pairs/a/home-folders": hang,
	}
	s := daemonAnswers(t, answers)
	s.busyWait = 100 * time.Millisecond
	start := time.Now()
	if Busy(s) {
		t.Error("Busy = true without an answer")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Busy took %s", d)
	}
}

// Polls do not pile up folder lists that do not come back.
func TestBusyAsksForFoldersOnce(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/status":
			json.NewEncoder(w).Encode(api.Status{Pairs: []api.Pair{{Name: "a", State: "idle"}}})
		case "/v1/pairs/a/home-folders":
			asked.Add(1)
			<-release
			json.NewEncoder(w).Encode(api.HomeFolderList{Folders: []api.HomeFolderInfo{{State: "checking"}}})
		default:
			http.NotFound(w, r)
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	s := New(sock, &rec{})
	s.busyWait = 50 * time.Millisecond
	for range 3 {
		if Busy(s) {
			t.Fatal("Busy = true without an answer")
		}
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("asked %d times while the first question was open", n)
	}
	// The next poll gets the late answer of the open question, or asks again.
	s.busyWait = time.Second
	close(release)
	if !Busy(s) || !Busy(s) {
		t.Error("Busy = false after the answer")
	}
}

// A poll that joins an older question does not take its old "no" for an answer.
func TestBusyAsksAgainAfterAJoinedNo(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/status":
			json.NewEncoder(w).Encode(api.Status{Pairs: []api.Pair{{Name: "a", State: "idle"}}})
		case "/v1/pairs/a/home-folders":
			state := "checking"
			if asked.Add(1) == 1 {
				<-release
				state = "off" // what was true when it was asked
			}
			json.NewEncoder(w).Encode(api.HomeFolderList{Folders: []api.HomeFolderInfo{{State: state}}})
		default:
			http.NotFound(w, r)
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	s := New(sock, &rec{})
	s.busyWait = 20 * time.Millisecond
	if Busy(s) {
		t.Fatal("Busy = true without an answer")
	}
	s.busyWait = 5 * time.Second
	busy := make(chan bool)
	go func() { busy <- Busy(s) }()
	time.Sleep(100 * time.Millisecond) // it joins the open question
	close(release)
	if !<-busy {
		t.Error("Busy = false with a check running")
	}
	if n := asked.Load(); n != 2 {
		t.Errorf("asked %d times", n)
	}
}

type fakeUpdates struct {
	state update.State
	calls []string
}

func (f *fakeUpdates) State() update.State { return f.state }
func (f *fakeUpdates) Check(context.Context) (update.State, error) {
	f.calls = append(f.calls, "check")
	return f.state, nil
}
func (f *fakeUpdates) Start() error { f.calls = append(f.calls, "start"); return nil }
func (f *fakeUpdates) Now()         { f.calls = append(f.calls, "now") }
func (f *fakeUpdates) Cancel()      { f.calls = append(f.calls, "cancel") }

func TestUpdateMethods(t *testing.T) {
	f := &fakeUpdates{state: update.State{Phase: update.PhaseAvailable, Version: "1.2.0"}}
	s := New("", &rec{})
	UseUpdates(s, f)
	if got := s.UpdateState(); got != f.state {
		t.Errorf("UpdateState = %+v", got)
	}
	if got, err := s.CheckUpdate(); err != nil || got != f.state {
		t.Errorf("CheckUpdate = %+v, %v", got, err)
	}
	if err := s.StartUpdate(); err != nil {
		t.Error(err)
	}
	s.UpdateNow()
	s.CancelUpdate()
	if got := len(f.calls); got != 4 || f.calls[0] != "check" || f.calls[1] != "start" || f.calls[2] != "now" || f.calls[3] != "cancel" {
		t.Errorf("calls = %q", f.calls)
	}
}

func TestOpenUpdatePage(t *testing.T) {
	f := &fakeUpdates{}
	s := New("", &rec{})
	UseUpdates(s, f)
	var opened []string
	s.open = func(target string) error { opened = append(opened, target); return nil }

	const releases = "https://github.com/ArkanArsalan/CloudFerry/releases/"
	f.state.PageURL = releases + "tag/v1.2.0-rc1"
	if err := s.OpenUpdatePage(); err != nil || len(opened) != 1 || opened[0] != f.state.PageURL {
		t.Fatalf("err %v, opened %q", err, opened)
	}
	// The page of all releases, for a development copy.
	f.state.PageURL = "https://github.com/ArkanArsalan/CloudFerry/releases"
	if err := s.OpenUpdatePage(); err != nil || len(opened) != 2 || opened[1] != f.state.PageURL {
		t.Fatalf("err %v, opened %q", err, opened)
	}
	for _, page := range []string{
		"", releases, "https://example.com/x", "http://github.com/ArkanArsalan/CloudFerry/releases/tag/v1",
		"https://github.com/ArkanArsalan/Other/releases/tag/v1", "https://github.com.evil.com/ArkanArsalan/CloudFerry/releases/tag/v1",
		releases + "../../Other", releases + "tag/v1?x=1", releases + "%2e%2e/x", "file:///etc/passwd",
	} {
		f.state.PageURL = page
		if err := s.OpenUpdatePage(); err == nil {
			t.Errorf("opened %q", page)
		}
	}
	if len(opened) != 2 {
		t.Errorf("opened %q", opened)
	}
}
