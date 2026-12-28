package bridge

import (
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

func TestTrashBindingsAndProjectPage(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var b api.RestoreRequest
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+b.Pair+"|"+b.RunID+"|"+b.Path)
		mu.Unlock()
		if r.Method == "GET" {
			w.Write([]byte(`null`))
			return
		}
		w.Write([]byte(`{"restored_as":"a/b.txt"}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	var opened string
	s := New(sock, &rec{})
	s.open = func(target string) error { opened = target; return nil }
	items, err := s.GetTrash("p")
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("GetTrash = %v, %v; want an empty (not nil) list", items, err)
	}
	as, err := s.RestoreTrash("p", "run1", "a/b.txt")
	if err != nil || as != "a/b.txt" {
		t.Fatalf("RestoreTrash = %q, %v", as, err)
	}
	if err := s.OpenProjectPage(); err != nil || opened != ProjectURL {
		t.Fatalf("OpenProjectPage opened %q, %v", opened, err)
	}
	if err := s.OpenGoogleKeyGuide(); err != nil || opened != "https://rclone.org/drive/#making-your-own-client-id" {
		t.Fatalf("OpenGoogleKeyGuide opened %q, %v", opened, err)
	}
	want := []string{"GET /v1/trash?pair=p ||", "POST /v1/trash/restore? p|run1|a/b.txt"}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("daemon saw %q, want %q", got, want)
	}
}
