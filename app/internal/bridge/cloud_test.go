package bridge

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

func TestCloudOpenOnlyAllowedPaths(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "sync")
	inside, outside, cached := filepath.Join(local, "d", "a.txt"), filepath.Join(dir, "secret"), filepath.Join(dir, "cache", "b.txt")
	for _, p := range []string{inside, outside, cached} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	escape := filepath.Join(local, "link")
	if err := os.Symlink(outside, escape); err != nil {
		t.Skip(err)
	}
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/pairs/p", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(api.Pair{Local: local}) })
	mux.HandleFunc("/v1/pairs/p/cloud/jobs", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]api.CloudJob{{Kind: api.JobOpen, Results: []string{cached}}, {Kind: api.JobDownload, Results: []string{outside}}})
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	var opened string
	s := New(sock, &rec{})
	s.open = func(target string) error { opened = target; return nil }
	for p, ok := range map[string]bool{inside: true, cached: true, outside: false, escape: false,
		local + "/../secret": false, "d/a.txt": false} {
		opened = ""
		if err := s.CloudOpen("p", p); (err == nil) != ok || (opened != "") != ok {
			t.Errorf("CloudOpen(%q) = %v, opened %q", p, err, opened)
		}
	}
	if err := s.ShowLocal("p", inside); err != nil || opened != filepath.Dir(inside) {
		t.Errorf("ShowLocal: %q %v", opened, err)
	}
	if err := s.ShowLocal("p", local); err != nil || opened != local {
		t.Errorf("ShowLocal of the folder itself: %q %v", opened, err)
	}
	if err := s.ShowLocal("p", cached); err == nil {
		t.Error("ShowLocal outside the folder")
	}
}
