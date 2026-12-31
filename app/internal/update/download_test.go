package update

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestDownloadOK(t *testing.T) {
	f := newFixture(t, "deb")
	var got []byte
	var dirMode, fileMode os.FileMode
	f.onRun = func(_ string, args []string) {
		file := args[len(args)-1]
		got, _ = os.ReadFile(file)
		if d, err := os.Stat(filepath.Dir(file)); err == nil {
			dirMode = d.Mode().Perm()
		}
		if i, err := os.Stat(file); err == nil {
			fileMode = i.Mode().Perm()
		}
		if filepath.Dir(filepath.Dir(file)) != f.cache || filepath.Base(file) != debName {
			t.Errorf("file = %s", file)
		}
	}
	f.handle(debPath, func(w http.ResponseWriter, r *http.Request) {
		if ua := r.UserAgent(); ua != "CloudFerry" {
			t.Errorf("User-Agent = %q", ua)
		}
		// GitHub sends the download on to another HTTPS host.
		http.Redirect(w, r, "https://objects.invalid/file", http.StatusFound)
	})
	f.handle("/file", content(f.body))
	f.start()
	f.waitRelaunch()
	// Windows has no modes: there the folder's permissions apply.
	wrongModes := runtime.GOOS != "windows" && (dirMode != 0o700 || fileMode != 0o644)
	if string(got) != string(f.body) || wrongModes {
		t.Errorf("file %q, folder %v, file %v", got, dirMode, fileMode)
	}
}

func TestDownloadFails(t *testing.T) {
	const damaged = "The download is damaged. Try again."
	const failed = "The download failed. Check your internet connection and try again."
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	toHTTP := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.invalid/file", http.StatusFound)
	}
	stall := func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("the"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	silent := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	cut := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "15")
		w.Write([]byte("the"))
	}
	sums := func(format string, a ...any) http.HandlerFunc { return content(fmt.Appendf(nil, format, a...)) }

	tests := []struct {
		name, path string
		h          http.HandlerFunc
		want       string
	}{
		{"wrong sum", debPath, content([]byte("the old package")), damaged},
		{"name not in SHA256SUMS", sumsPath, sums("%x  other.deb\n", sha256.Sum256(nil)), damaged},
		{"SHA256SUMS over 1 MB", sumsPath, content(make([]byte, maxAnswer+1)), damaged},
		{"more than announced", debPath, content([]byte("the new package and more")), damaged},
		{"HTTP error", debPath, status(http.StatusNotFound), failed},
		{"SHA256SUMS HTTP error", sumsPath, status(http.StatusInternalServerError), failed},
		{"broken connection", debPath, cut, failed},
		{"redirect to http", debPath, toHTTP, failed},
		{"SHA256SUMS redirect to http", sumsPath, toHTTP, failed},
		{"no more data", debPath, stall, failed},
		{"no answer", debPath, silent, failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, "deb")
			f.check()
			f.u.stall = 500 * time.Millisecond
			f.handle("/file", content(f.body)) // where the http:// redirects point
			f.handle(tt.path, tt.h)
			f.start()
			s := f.waitFor(PhaseFailed)
			if s.Error != tt.want {
				t.Errorf("error = %q, want %q", s.Error, tt.want)
			}
			if len(f.commands()) != 0 || len(f.files()) != 0 {
				t.Errorf("commands %v, files %v", f.commands(), f.files())
			}
			// Try again works.
			f.u.stall = time.Minute
			f.publish(debName, f.body)
			f.start()
			f.waitRelaunch()
		})
	}
}

// The limit is on the time without data, not on the whole download.
func TestDownloadSlow(t *testing.T) {
	f := newFixture(t, "deb")
	f.check()
	f.u.stall = 500 * time.Millisecond
	f.u.o.Client.Timeout = 300 * time.Millisecond // ignored for downloads
	f.handle(debPath, func(w http.ResponseWriter, _ *http.Request) {
		for _, part := range [][]byte{f.body[:5], f.body[5:10], f.body[10:]} {
			time.Sleep(200 * time.Millisecond)
			w.Write(part)
			w.(http.Flusher).Flush()
		}
	})
	f.start()
	f.waitRelaunch()
}

func TestDownloadTooLarge(t *testing.T) {
	f := newFixture(t, "deb")
	if f.u.maxFile != 200<<20 || f.u.stall != time.Minute {
		t.Errorf("maxFile %d, stall %v", f.u.maxFile, f.u.stall)
	}
	f.u.maxFile = int64(len(f.body)) - 1
	f.start()
	if s := f.waitFor(PhaseFailed); s.Error != "The download is damaged. Try again." {
		t.Errorf("error = %q", s.Error)
	}
	if len(f.commands()) != 0 || len(f.files()) != 0 {
		t.Errorf("commands %v, files %v", f.commands(), f.files())
	}
}

func TestDownloadCannotSave(t *testing.T) {
	f := newFixture(t, "deb")
	if err := os.WriteFile(f.cache, nil, 0o600); err != nil { // a file where the folder must be
		t.Fatal(err)
	}
	f.start()
	want := "Could not save the download. Check the free disk space and try again."
	if s := f.waitFor(PhaseFailed); s.Error != want {
		t.Errorf("error = %q", s.Error)
	}
}
