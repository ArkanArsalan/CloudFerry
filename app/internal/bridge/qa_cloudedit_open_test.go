package bridge

import (
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// After a daemon restart there are no jobs: only a tracked copy may be opened,
// and upload/copy results (cloud paths) never.
func TestQACloudOpenAfterRestartOnlyTrackedCopies(t *testing.T) {
	dir := t.TempDir()
	tracked := filepath.Join(dir, "cache", "id", "a.txt")
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/pairs/p", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.Pair{Local: filepath.Join(dir, "sync")})
	})
	mux.HandleFunc("/v1/pairs/p/cloud/jobs", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]api.CloudJob{{Kind: api.JobUpload, Results: []string{"/etc/passwd"}}})
	})
	mux.HandleFunc("/v1/pairs/p/cloud/edits", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]api.CloudEdit{{ID: "1", Path: "a.txt", Local: tracked}})
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	var opened []string
	s := New(sock, &rec{})
	s.open = func(target string) error { opened = append(opened, target); return nil }
	if err := s.CloudOpen("p", tracked); err != nil {
		t.Errorf("tracked copy: %v", err)
	}
	for _, p := range []string{"/etc/passwd", "a.txt", filepath.Join(filepath.Dir(tracked), "other"), filepath.Dir(tracked), "https://example.com"} {
		if err := s.CloudOpen("p", p); err == nil {
			t.Errorf("CloudOpen(%q) was allowed", p)
		}
	}
	if len(opened) != 1 || opened[0] != tracked {
		t.Errorf("opened %v", opened)
	}
}
