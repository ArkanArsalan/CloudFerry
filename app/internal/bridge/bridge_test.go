package bridge

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

type rec struct {
	mu  sync.Mutex
	got []string // "name" or "name:seq"
}

func (r *rec) Emit(name string, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch d := data.(type) {
	case api.Event:
		r.got = append(r.got, name+":"+d.Kind+":"+itoa(d.Seq))
	case DaemonState:
		if d.Up {
			r.got = append(r.got, name+":up")
		} else {
			r.got = append(r.got, name+":down")
		}
	}
}

func (r *rec) has(want string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, g := range r.got {
		if g == want {
			return true
		}
	}
	return false
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// fakeDaemon serves /v1/events: it sends the given events, then ends the stream.
func fakeDaemon(t *testing.T, sock string, sinces chan<- string, evs ...api.Event) *http.Server {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/events", func(w http.ResponseWriter, r *http.Request) {
		sinces <- r.URL.Query().Get("since")
		enc := json.NewEncoder(w)
		for _, e := range evs {
			enc.Encode(e)
		}
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	return srv
}

func TestRunForwardsEventsAndReconnectsWithSince(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	r := &rec{}
	s := New(sock, r)
	s.Retry = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { Follow(ctx, s); close(done) }()

	waitFor := func(want string) {
		t.Helper()
		for i := 0; i < 200 && !r.has(want); i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if !r.has(want) {
			t.Fatalf("event %q never arrived; got %v", want, r.got)
		}
	}

	// No daemon yet: the frontend is told it is down.
	waitFor(EventDaemon + ":down")

	sinces := make(chan string, 10)
	srv := fakeDaemon(t, sock, sinces,
		api.Event{Seq: 7, Pair: "p", Kind: "state", Data: json.RawMessage(`{}`)},
		api.Event{Seq: 8, Pair: "p", Kind: "transfer", Data: json.RawMessage(`{}`)})
	waitFor(EventDaemon + ":up")
	waitFor(EventStream + ":transfer:8")
	srv.Close() // the daemon goes away

	waitFor(EventDaemon + ":down")
	// It comes back (new socket file): the client asks for events after seq 8.
	srv = fakeDaemon(t, sock, sinces, api.Event{Seq: 9, Pair: "p", Kind: "error", Data: json.RawMessage(`{}`)})
	defer srv.Close()
	waitFor(EventStream + ":error:9")

	var seen []string
	for len(sinces) > 0 {
		seen = append(seen, <-sinces)
	}
	if len(seen) < 2 || seen[0] != "" || seen[len(seen)-1] != "8" {
		t.Fatalf("since values = %q, want first empty (no replay) and last 8", seen)
	}
	cancel()
	<-done
}

func TestFolderBindingsReachTheDaemon(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var b api.FolderOffRequest
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+strconv.FormatBool(b.RemoveLocal))
		mu.Unlock()
		if r.URL.Path == "/v1/pairs/p/folders" {
			w.Write([]byte(`{"mode":"units"}`))
			return
		}
		w.Write([]byte(`{}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	s := New(sock, &rec{})
	l, err := s.Folders("p")
	if err != nil || l.Mode != "units" || l.Folders == nil {
		t.Fatalf("folders: %+v %v", l, err)
	}
	if _, err := s.FolderOff("p", "My Docs", true); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := "POST /v1/pairs/p/folders/My Docs/off true"
	if len(got) != 2 || got[1] != want {
		t.Fatalf("got %q, want second %q", got, want)
	}
}

func TestConfirmDeletesCallsDaemonAndKeepsItsMessage(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/v1/pairs/late/confirm-deletes" {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":{"code":"conflict","message":"the folder is not stopped by the delete guard"}}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	s := New(sock, &rec{})
	if err := s.ConfirmDeletes("p"); err != nil {
		t.Fatal(err)
	}
	err = s.ConfirmDeletes("late")
	if err == nil || !strings.Contains(err.Error(), "not stopped by the delete guard") {
		t.Fatalf("409 message lost: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "POST /v1/pairs/p/confirm-deletes" {
		t.Fatalf("got %q", got)
	}
}

func TestHomeFolderBindingsReachTheDaemon(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var b api.LinkApplyRequest
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+b.Token)
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/pairs/p/home-folders":
			w.Write([]byte(`{"mode":"whole"}`))
		case "/v1/pairs/p/home-folders/Pictures/preview":
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":{"code":"conflict","message":"enable folder mode first"}}`))
		default:
			w.Write([]byte(`{}`))
		}
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	s := New(sock, &rec{})
	l, err := s.HomeFolders("p")
	if err != nil || l.Mode != "whole" || l.Folders == nil {
		t.Fatalf("home folders: %+v %v", l, err)
	}
	if _, err := s.HomeFolderPreview("p", "Pictures"); err == nil || !strings.Contains(err.Error(), "enable folder mode first") {
		t.Fatalf("refusal not kept as is: %v", err)
	}
	if _, err := s.HomeFolderApply("p", "Documents", "tok"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HomeFolderCancel("p", "Documents"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HomeFolderOff("p", "Documents"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"GET /v1/pairs/p/home-folders ",
		"POST /v1/pairs/p/home-folders/Pictures/preview ",
		"POST /v1/pairs/p/home-folders/Documents/apply tok",
		"POST /v1/pairs/p/home-folders/Documents/cancel ",
		"POST /v1/pairs/p/home-folders/Documents/off ",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestHomeFilesAndHomeModeAddPairReachTheDaemon(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+string(b))
		mu.Unlock()
		if r.URL.Path == "/v1/pairs/p/home-files/preview" {
			w.Write([]byte(`{"token":"t1","upload_count":2}`))
			return
		}
		w.Write([]byte(`{}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	s := New(sock, &rec{})
	if _, err := s.AddPair(api.AddPairRequest{Name: "p", RemotePath: "Fedora Link", HomeMode: true}); err != nil {
		t.Fatal(err)
	}
	pv, err := s.HomeFilesPreview("p")
	if err != nil || pv.Token != "t1" || pv.UploadCount != 2 {
		t.Fatalf("preview: %+v %v", pv, err)
	}
	if _, err := s.HomeFilesApply("p", "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HomeFilesCancel("p"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HomeFilesOff("p"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 5 || !strings.Contains(got[0], `"home_mode":true`) ||
		!strings.HasPrefix(got[2], "POST /v1/pairs/p/home-files/apply") || !strings.Contains(got[2], "t1") ||
		!strings.HasPrefix(got[3], "POST /v1/pairs/p/home-files/cancel") || !strings.HasPrefix(got[4], "POST /v1/pairs/p/home-files/off") {
		t.Fatalf("got %q", got)
	}
}

func TestHomeFoldersKeepsSizesAndRootFiles(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/pairs/p/home-folders", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"mode":"units","home_mode":true,"folders":[{"name":"Documents","state":"off","where":"both","size_bytes":-1,"suggested":true}],"root_files":{"state":"off","count":3,"size_bytes":10}}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	l, err := New(sock, &rec{}).HomeFolders("p")
	if err != nil || !l.HomeMode || l.RootFiles == nil || l.RootFiles.Count != 3 ||
		len(l.Folders) != 1 || l.Folders[0].SizeBytes != -1 || !l.Folders[0].Suggested || l.Folders[0].Where != "both" {
		t.Fatalf("got %+v %v", l, err)
	}
}

func TestHomeChecksReachTheDaemon(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+string(b))
		mu.Unlock()
		w.Write([]byte(`{}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	s := New(sock, &rec{})
	if _, err := s.HomeFolderCheck("p", "Documents", "quick"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HomeFilesCheck("p", "full"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || !strings.HasPrefix(got[0], "POST /v1/pairs/p/home-folders/Documents/check") || !strings.Contains(got[0], `"mode":"quick"`) ||
		!strings.HasPrefix(got[1], "POST /v1/pairs/p/home-files/check") || !strings.Contains(got[1], `"mode":"full"`) {
		t.Fatalf("got %q", got)
	}
}

func TestOpenAuthURLOnlyOpensTheLocalSignInPage(t *testing.T) {
	var opened []string
	s := New("/nonexistent", nil)
	s.open = func(u string) error { opened = append(opened, u); return nil }
	const good = "http://127.0.0.1:53682/auth?state=Ab_c-123"
	for _, bad := range []string{"", "https://evil.example/", "http://127.0.0.1:53682/auth?state=a&next=x",
		"http://127.0.0.1:9/auth?state=a", "http://127.0.0.1:53682/auth?state=a\nfile:///x"} {
		if err := s.OpenAuthURL(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if err := s.OpenAuthURL(good); err != nil || len(opened) != 1 || opened[0] != good {
		t.Errorf("opened %v, err %v", opened, err)
	}
}

func TestSetProviderKeyReachesTheDaemon(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var b api.ProviderKeyRequest
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got = r.Method + " " + r.URL.Path + " " + b.ClientID + " " + b.ClientSecret
		mu.Unlock()
		w.Write([]byte(`{"signed_out":true,"own_key":true}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	p, err := New(sock, &rec{}).SetProviderKey("p", "id", "secret")
	if err != nil || !p.OwnKey || !p.SignedOut {
		t.Fatalf("pair: %+v %v", p, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got != "PUT /v1/pairs/p/provider-key id secret" {
		t.Fatalf("got %q", got)
	}
}
