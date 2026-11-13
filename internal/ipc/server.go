package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Backend is what the daemon provides to the API. Errors wrap ErrNotFound,
// ErrConflict or ErrBadRequest; anything else is reported as "internal".
type Backend interface {
	Status() Status
	Pair(name string) (Pair, bool)
	SyncNow(name string) error
	SyncAll()
	Pause(name string) (Pair, error)
	Resume(name string) (Pair, error)
	ConfirmDeletes(name string) error
}

// SocketPath is where the daemon listens inside the runtime directory.
func SocketPath(runtimeDir string) string { return filepath.Join(runtimeDir, "daemon.sock") }

// Serve listens on socketPath and serves the API until ctx is cancelled.
func Serve(ctx context.Context, socketPath string, b Backend) error {
	ln, err := Listen(socketPath)
	if err != nil {
		return err
	}
	return ServeListener(ctx, ln, b)
}

// Listen prepares the socket: directory 0700, refuses if another daemon
// answers, replaces a stale socket file, socket mode 0600.
func Listen(socketPath string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(socketPath); err == nil {
		h, herr := (&Client{SocketPath: socketPath}).Health()
		switch {
		case herr == nil:
			return nil, fmt.Errorf("another CloudFerry (PID %d) is already running and answers on %s", h.PID, socketPath)
		case !errors.Is(herr, ErrNoDaemon):
			return nil, fmt.Errorf("something is listening on %s but it is not CloudFerry's API: %v", socketPath, herr)
		case fi.Mode().Type() != fs.ModeSocket:
			return nil, fmt.Errorf("%s exists and is not a socket; remove it by hand", socketPath)
		}
		if err := os.Remove(socketPath); err != nil { // stale: nobody answers
			return nil, err
		}
	}
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// ServeListener serves the API on ln until ctx is cancelled, then shuts down
// and removes the socket file.
func ServeListener(ctx context.Context, ln net.Listener, b Backend) error {
	started := time.Now().UTC()
	srv := &http.Server{Handler: newHandler(b, started), ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		ln.Close()
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := srv.Shutdown(sctx)
	if err != nil {
		srv.Close()
	}
	if addr, ok := ln.Addr().(*net.UnixAddr); ok {
		_ = os.Remove(addr.Name)
	}
	<-errc
	return err
}

func newHandler(b Backend, started time.Time) http.Handler {
	mux := http.NewServeMux()
	pid := os.Getpid()
	version := Version
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, Health{Version: version, PID: pid})
	})
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		st := b.Status()
		st.Daemon = DaemonInfo{Version: version, PID: pid, Started: started}
		if st.Pairs == nil {
			st.Pairs = []Pair{}
		}
		for i := range st.Pairs {
			st.Pairs[i].normalize()
		}
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("GET /v1/pairs/{name}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := b.Pair(r.PathValue("name"))
		if !ok {
			writeErr(w, notFound(r.PathValue("name")))
			return
		}
		p.normalize()
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("POST /v1/pairs/{name}/sync", func(w http.ResponseWriter, r *http.Request) {
		if err := b.SyncNow(r.PathValue("name")); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, struct{}{})
	})
	mux.HandleFunc("POST /v1/sync", func(w http.ResponseWriter, r *http.Request) {
		b.SyncAll()
		writeJSON(w, http.StatusAccepted, struct{}{})
	})
	for action, f := range map[string]func(string) (Pair, error){"pause": b.Pause, "resume": b.Resume} {
		mux.HandleFunc("POST /v1/pairs/{name}/"+action, func(w http.ResponseWriter, r *http.Request) {
			p, err := f(r.PathValue("name"))
			if err != nil {
				writeErr(w, err)
				return
			}
			p.normalize()
			writeJSON(w, http.StatusOK, p)
		})
	}
	mux.HandleFunc("POST /v1/pairs/{name}/confirm-deletes", func(w http.ResponseWriter, r *http.Request) {
		if err := b.ConfirmDeletes(r.PathValue("name")); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, struct{}{})
	})
	// TODO(B2): conflicts, history, events, trash, files/status.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, CodeNotFound, "there is no such API path: "+r.URL.Path)
	})
	return mux
}

// Version is reported by /v1/health; the daemon sets it before Serve.
var Version = "dev"

func notFound(name string) error { return fmt.Errorf("%w: there is no pair %q", ErrNotFound, name) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, Error{ErrorBody{Code: code, Message: msg}})
}

// writeErr maps a Backend error to an API answer.
func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, err.Error())
	case errors.Is(err, ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, err.Error())
	case errors.Is(err, ErrBadRequest):
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, CodeInternal, err.Error())
	}
}
