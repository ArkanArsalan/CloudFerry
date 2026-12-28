package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ArkanArsalan/CloudFerry/api"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/history"
)

// Backend is what the daemon provides to the API. Errors wrap api.ErrNotFound,
// api.ErrConflict or api.ErrBadRequest; anything else is reported as "internal".
type Backend interface {
	Status() api.Status
	Pair(name string) (api.Pair, bool)
	SyncNow(name string) error
	SyncAll()
	Pause(name string) (api.Pair, error)
	Resume(name string) (api.Pair, error)
	ConfirmDeletes(name string) error
	// History answers GET /v1/history; api.ErrUnavailable means the store is not usable.
	History(f api.HistoryFilter) ([]api.HistoryEntry, int64, error)
	// Conflicts lists the conflict copies of one pair (all pairs if "") that still exist.
	Conflicts(pair string) ([]api.Conflict, error)
	// ResolveConflict resolves one conflict copy (api.ResolveRequest). ctx bounds the wait for a running sync.
	ResolveConflict(ctx context.Context, req api.ResolveRequest) error
	// Config is the effective configuration, without secrets.
	Config() api.Config
	// Trash lists the trash of one pair (all pairs if "").
	Trash(pair string) ([]api.TrashItem, error)
	// RestoreTrash restores one trash item and returns the path it was restored to.
	RestoreTrash(pair, runID, path string) (string, error)
	// Events is the hub the event stream reads.
	Events() *Hub
}

// Onboarding is the part of the API that sets up a first folder (D-039): add
// a pair, sign in, link. A Backend that does not implement it answers
// 501 unavailable. Errors are mapped like Backend errors.
type Onboarding interface {
	AddPair(ctx context.Context, req api.AddPairRequest) (api.Pair, error)
	LoginStart(ctx context.Context, name string, req api.LoginStartRequest) (api.LoginStep, error)
	LoginContinue(ctx context.Context, name string, req api.LoginContinueRequest) (api.LoginStep, error)
	// SignOut removes the saved sign-in and pauses the pair (D-053).
	SignOut(ctx context.Context, name string) (api.Pair, error)
	// LoginCancel stops the browser sign-in of the pair (FR-43).
	LoginCancel(ctx context.Context, name string) (api.Pair, error)
	// SwitchProvider signs the pair out and changes its cloud (FR-43).
	SwitchProvider(ctx context.Context, name, provider string) (api.Pair, error)
	// SetProviderKey saves or removes the user's own Google key (FR-46).
	SetProviderKey(ctx context.Context, name string, req api.ProviderKeyRequest) (api.Pair, error)
	LinkPreview(ctx context.Context, name string) (api.LinkPreview, error)
	// LinkApply is the only API path to a first link (invariant I1): it needs the token of a preview.
	LinkApply(ctx context.Context, name, token string) (api.Pair, error)
}

// Folders is the part of the API that switches a pair's top-level folders on
// and off (FR-39, D-040). A Backend that does not implement it answers 501
// unavailable. Errors are mapped like Backend errors. Every call that changes
// anything is started by the user (invariant I1).
type Folders interface {
	Folders(ctx context.Context, name string) (api.FolderList, error)
	FoldersEnable(ctx context.Context, name string, req api.FoldersEnableRequest) (api.FoldersEnableResult, error)
	FoldersDisable(ctx context.Context, name string, req api.FoldersDisableRequest) (api.FoldersDisableResult, error)
	FolderPreview(ctx context.Context, name, folder string) (api.LinkPreview, error)
	// FolderApply needs the token of a preview, like LinkApply.
	FolderApply(ctx context.Context, name, folder, token string) (api.Pair, error)
	FolderOff(ctx context.Context, name, folder string, req api.FolderOffRequest) (api.FolderOffResult, error)
}

// HomeFiles is the part of the API for the files directly in the home folder
// of a home mode pair (D-048).
type HomeFiles interface {
	HomeFilesPreview(ctx context.Context, name string) (api.LinkPreview, error)
	// HomeFilesApply queues the first link and returns at once; the link runs in the background.
	HomeFilesApply(ctx context.Context, name, token string) (api.Pair, error)
	HomeFilesCancel(ctx context.Context, name string) (api.Pair, error)
	// HomeFilesCheck queues the background check and returns at once (D-049).
	HomeFilesCheck(ctx context.Context, name string, req api.CheckRequest) (api.Pair, error)
	HomeFilesOff(ctx context.Context, name string) (api.FolderOffResult, error)
}

// HomeFolders is the part of the API for home folders (D-046).
type HomeFolders interface {
	HomeFolders(ctx context.Context, name string) (api.HomeFolderList, error)
	HomeFolderPreview(ctx context.Context, name, folder string) (api.LinkPreview, error)
	// HomeFolderApply queues the first link and returns at once; the link runs in the background.
	HomeFolderApply(ctx context.Context, name, folder, token string) (api.Pair, error)
	HomeFolderCancel(ctx context.Context, name, folder string) (api.Pair, error)
	// HomeFolderCheck queues the background check and returns at once (D-049).
	HomeFolderCheck(ctx context.Context, name, folder string, req api.CheckRequest) (api.Pair, error)
	HomeFolderOff(ctx context.Context, name, folder string) (api.FolderOffResult, error)
}

// CloudFolders is the part of the API that renames or changes the pair's
// cloud folder (D-054). A Backend that does not implement it answers 501.
type CloudFolders interface {
	CloudFolderRename(ctx context.Context, name, newName string) (api.Pair, error)
	CloudFolderSwitch(ctx context.Context, name, newName string) (api.Pair, error)
}

// CloudBrowser is the part of the API that lists the pair's whole cloud drive,
// one folder at a time, read-only (D-056). A Backend that does not implement it
// answers 501. path has been checked with api.CheckCloudPath.
type CloudBrowser interface {
	CloudList(ctx context.Context, name, path string) (api.CloudListing, error)
}

// FileStatuser is the part of the API that answers per-file states (FR-20).
// A Backend that does not implement it answers 501 unavailable.
type FileStatuser interface {
	FileStatus(paths []string) []api.FileState
}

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
		h, herr := (&api.Client{SocketPath: socketPath}).Health()
		switch {
		case herr == nil:
			return nil, fmt.Errorf("another CloudFerry (PID %d) is already running and answers on %s", h.PID, socketPath)
		case !errors.Is(herr, api.ErrNoDaemon):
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
	// BaseContext: cancelling ctx ends the event streams, so Shutdown does not wait for them.
	srv := &http.Server{Handler: newHandler(b, started), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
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
		writeJSON(w, http.StatusOK, api.Health{Version: version, PID: pid})
	})
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		st := b.Status()
		st.Daemon = api.DaemonInfo{Version: version, PID: pid, Started: started}
		if st.Pairs == nil {
			st.Pairs = []api.Pair{}
		}
		for i := range st.Pairs {
			st.Pairs[i].Normalize()
		}
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("GET /v1/pairs/{name}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := b.Pair(r.PathValue("name"))
		if !ok {
			writeErr(w, notFound(r.PathValue("name")))
			return
		}
		p.Normalize()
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
	for action, f := range map[string]func(string) (api.Pair, error){"pause": b.Pause, "resume": b.Resume} {
		mux.HandleFunc("POST /v1/pairs/{name}/"+action, func(w http.ResponseWriter, r *http.Request) {
			p, err := f(r.PathValue("name"))
			if err != nil {
				writeErr(w, err)
				return
			}
			p.Normalize()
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
	onboarding(mux, b)
	folders(mux, b)
	homeFolders(mux, b)
	registerCloudFolders(mux, b)
	registerCloudList(mux, b)
	registerCloudFiles(mux, b)
	registerCloudEditor(mux, b)
	registerCloudEdits(mux, b)
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := api.HistoryFilter{Pair: q.Get("pair"), Kind: q.Get("kind"), Q: q.Get("q")}
		if v := q.Get("before"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				writeError(w, http.StatusBadRequest, api.CodeBadRequest, "before must be a whole number")
				return
			}
			f.Before = n
		}
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > history.MaxLimit {
				writeError(w, http.StatusBadRequest, api.CodeBadRequest, "limit must be a whole number from 1 to "+strconv.Itoa(history.MaxLimit))
				return
			}
			f.Limit = n
		}
		es, next, err := b.History(f)
		if err != nil {
			writeErr(w, err)
			return
		}
		page := api.HistoryPage{Entries: es}
		if page.Entries == nil {
			page.Entries = []api.HistoryEntry{}
		}
		if next > 0 {
			page.NextBefore = &next
		}
		writeJSON(w, http.StatusOK, page)
	})
	mux.HandleFunc("GET /v1/conflicts", func(w http.ResponseWriter, r *http.Request) {
		cs, err := b.Conflicts(r.URL.Query().Get("pair"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if cs == nil {
			cs = []api.Conflict{}
		}
		writeJSON(w, http.StatusOK, cs)
	})
	mux.HandleFunc("POST /v1/conflicts/resolve", func(w http.ResponseWriter, r *http.Request) {
		var req api.ResolveRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Pair == "" || req.Path == "" || req.Copy == "" || req.Keep == "" {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"pair", "path", "copy", "keep"}`)
			return
		}
		if err := b.ResolveConflict(r.Context(), req); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct{}{})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		cfg := b.Config()
		if cfg.Pairs == nil {
			cfg.Pairs = []api.ConfigPair{}
		}
		for i := range cfg.Pairs {
			if cfg.Pairs[i].Ignore == nil {
				cfg.Pairs[i].Ignore = []string{}
			}
		}
		writeJSON(w, http.StatusOK, cfg)
	})
	mux.HandleFunc("GET /v1/trash", func(w http.ResponseWriter, r *http.Request) {
		items, err := b.Trash(r.URL.Query().Get("pair"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if items == nil {
			items = []api.TrashItem{}
		}
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("POST /v1/trash/restore", func(w http.ResponseWriter, r *http.Request) {
		var req api.RestoreRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Pair == "" || req.RunID == "" || req.Path == "" {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"pair", "run_id", "path"}`)
			return
		}
		as, err := b.RestoreTrash(req.Pair, req.RunID, req.Path)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, api.RestoreResult{RestoredAs: as})
	})
	mux.HandleFunc("GET /v1/files/status", func(w http.ResponseWriter, r *http.Request) {
		fs, ok := b.(FileStatuser)
		if !ok {
			writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot report file states")
			return
		}
		paths := r.URL.Query()["path"]
		if len(paths) > api.MaxFileStatusPaths {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("at most %d paths per request", api.MaxFileStatusPaths))
			return
		}
		for _, p := range paths {
			if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
				writeError(w, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("path %q is not an absolute path", p))
				return
			}
		}
		out := fs.FileStatus(paths)
		if out == nil {
			out = []api.FileState{}
		}
		writeJSON(w, http.StatusOK, out)
	})
	registerStartup(mux, b)
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) { serveEvents(w, r, b) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "there is no such API path: "+r.URL.Path)
	})
	return mux
}

// onboarding registers the setup endpoints (docs/API.md). The bodies can carry
// a password: they are never logged.
func onboarding(mux *http.ServeMux, b Backend) {
	ob, ok := b.(Onboarding)
	handle := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !ok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot set up folders")
				return
			}
			f(w, r)
		})
	}
	post := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) { handle("POST "+pattern, f) }
	decode := func(w http.ResponseWriter, r *http.Request, v any) bool {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v); err != nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "the body is not valid JSON of the expected shape")
			return false
		}
		return true
	}
	post("/v1/pairs", func(w http.ResponseWriter, r *http.Request) {
		var req api.AddPairRequest
		if !decode(w, r, &req) {
			return
		}
		p, err := ob.AddPair(r.Context(), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusCreated, p)
	})
	post("/v1/pairs/{name}/login/start", func(w http.ResponseWriter, r *http.Request) {
		var req api.LoginStartRequest
		if !decode(w, r, &req) {
			return
		}
		st, err := ob.LoginStart(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	})
	post("/v1/pairs/{name}/login/continue", func(w http.ResponseWriter, r *http.Request) {
		var req api.LoginContinueRequest
		if !decode(w, r, &req) {
			return
		}
		st, err := ob.LoginContinue(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	})
	post("/v1/pairs/{name}/signout", func(w http.ResponseWriter, r *http.Request) {
		p, err := ob.SignOut(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	post("/v1/pairs/{name}/login/cancel", func(w http.ResponseWriter, r *http.Request) {
		p, err := ob.LoginCancel(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	post("/v1/pairs/{name}/provider", func(w http.ResponseWriter, r *http.Request) {
		var req api.ProviderRequest
		if !decode(w, r, &req) {
			return
		}
		p, err := ob.SwitchProvider(r.Context(), r.PathValue("name"), req.Provider)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	handle("PUT /v1/pairs/{name}/provider-key", func(w http.ResponseWriter, r *http.Request) {
		var req api.ProviderKeyRequest
		if !decode(w, r, &req) {
			return
		}
		p, err := ob.SetProviderKey(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	post("/v1/pairs/{name}/link/preview", func(w http.ResponseWriter, r *http.Request) {
		pv, err := ob.LinkPreview(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pv)
	})
	post("/v1/pairs/{name}/link/apply", func(w http.ResponseWriter, r *http.Request) {
		var req api.LinkApplyRequest
		if !decode(w, r, &req) {
			return
		}
		if req.Token == "" {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"token"} of a link preview`)
			return
		}
		p, err := ob.LinkApply(r.Context(), r.PathValue("name"), req.Token)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
}

// folders registers the folder-toggle endpoints (docs/API.md).
func folders(mux *http.ServeMux, b Backend) {
	fb, ok := b.(Folders)
	handle := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !ok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot switch folders")
				return
			}
			f(w, r)
		})
	}
	decode := func(w http.ResponseWriter, r *http.Request, v any) bool {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v); err != nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "the body is not valid JSON of the expected shape")
			return false
		}
		return true
	}
	handle("GET /v1/pairs/{name}/folders", func(w http.ResponseWriter, r *http.Request) {
		l, err := fb.Folders(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if l.Folders == nil {
			l.Folders = []api.FolderInfo{}
		}
		writeJSON(w, http.StatusOK, l)
	})
	handle("POST /v1/pairs/{name}/folders/enable", func(w http.ResponseWriter, r *http.Request) {
		var req api.FoldersEnableRequest
		if !decode(w, r, &req) {
			return
		}
		res, err := fb.FoldersEnable(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		if res.Linked == nil {
			res.Linked = []string{}
		}
		if res.Off == nil {
			res.Off = []string{}
		}
		writeJSON(w, http.StatusOK, res)
	})
	handle("POST /v1/pairs/{name}/folders/disable", func(w http.ResponseWriter, r *http.Request) {
		var req api.FoldersDisableRequest
		if !decode(w, r, &req) {
			return
		}
		res, err := fb.FoldersDisable(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		if res.Included == nil {
			res.Included = []string{}
		}
		writeJSON(w, http.StatusOK, res)
	})
	handle("POST /v1/pairs/{name}/folders/{folder}/preview", func(w http.ResponseWriter, r *http.Request) {
		pv, err := fb.FolderPreview(r.Context(), r.PathValue("name"), r.PathValue("folder"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pv)
	})
	handle("POST /v1/pairs/{name}/folders/{folder}/apply", func(w http.ResponseWriter, r *http.Request) {
		var req api.LinkApplyRequest
		if !decode(w, r, &req) {
			return
		}
		if req.Token == "" {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"token"} of a folder preview`)
			return
		}
		p, err := fb.FolderApply(r.Context(), r.PathValue("name"), r.PathValue("folder"), req.Token)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	handle("POST /v1/pairs/{name}/folders/{folder}/off", func(w http.ResponseWriter, r *http.Request) {
		var req api.FolderOffRequest
		if r.ContentLength != 0 && !decode(w, r, &req) {
			return
		}
		res, err := fb.FolderOff(r.Context(), r.PathValue("name"), r.PathValue("folder"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

// homeFolders registers the home-folder endpoints (docs/API.md).
func homeFolders(mux *http.ServeMux, b Backend) {
	hb, ok := b.(HomeFolders)
	handle := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !ok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot switch home folders")
				return
			}
			f(w, r)
		})
	}
	handle("GET /v1/pairs/{name}/home-folders", func(w http.ResponseWriter, r *http.Request) {
		l, err := hb.HomeFolders(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if l.Folders == nil {
			l.Folders = []api.HomeFolderInfo{}
		}
		writeJSON(w, http.StatusOK, l)
	})
	handle("POST /v1/pairs/{name}/home-folders/{folder}/preview", func(w http.ResponseWriter, r *http.Request) {
		pv, err := hb.HomeFolderPreview(r.Context(), r.PathValue("name"), r.PathValue("folder"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pv)
	})
	handle("POST /v1/pairs/{name}/home-folders/{folder}/apply", func(w http.ResponseWriter, r *http.Request) {
		var req api.LinkApplyRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Token == "" {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"token"} of a home folder preview`)
			return
		}
		p, err := hb.HomeFolderApply(r.Context(), r.PathValue("name"), r.PathValue("folder"), req.Token)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	handle("POST /v1/pairs/{name}/home-folders/{folder}/check", func(w http.ResponseWriter, r *http.Request) {
		req, ok := readCheckRequest(w, r)
		if !ok {
			return
		}
		p, err := hb.HomeFolderCheck(r.Context(), r.PathValue("name"), r.PathValue("folder"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	handle("POST /v1/pairs/{name}/home-folders/{folder}/cancel", func(w http.ResponseWriter, r *http.Request) {
		p, err := hb.HomeFolderCancel(r.Context(), r.PathValue("name"), r.PathValue("folder"))
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	handle("POST /v1/pairs/{name}/home-folders/{folder}/off", func(w http.ResponseWriter, r *http.Request) {
		res, err := hb.HomeFolderOff(r.Context(), r.PathValue("name"), r.PathValue("folder"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	// The files directly in the home folder (home mode, D-048).
	fb, fok := b.(HomeFiles)
	files := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !fok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot sync the files in the home folder")
				return
			}
			f(w, r)
		})
	}
	files("POST /v1/pairs/{name}/home-files/preview", func(w http.ResponseWriter, r *http.Request) {
		pv, err := fb.HomeFilesPreview(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pv)
	})
	files("POST /v1/pairs/{name}/home-files/apply", func(w http.ResponseWriter, r *http.Request) {
		var req api.LinkApplyRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Token == "" {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"token"} of a home-files preview`)
			return
		}
		p, err := fb.HomeFilesApply(r.Context(), r.PathValue("name"), req.Token)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	files("POST /v1/pairs/{name}/home-files/check", func(w http.ResponseWriter, r *http.Request) {
		req, ok := readCheckRequest(w, r)
		if !ok {
			return
		}
		p, err := fb.HomeFilesCheck(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	files("POST /v1/pairs/{name}/home-files/cancel", func(w http.ResponseWriter, r *http.Request) {
		p, err := fb.HomeFilesCancel(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		p.Normalize()
		writeJSON(w, http.StatusOK, p)
	})
	files("POST /v1/pairs/{name}/home-files/off", func(w http.ResponseWriter, r *http.Request) {
		res, err := fb.HomeFilesOff(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

// registerCloudFolders adds the cloud-folder endpoints (D-054).
func registerCloudFolders(mux *http.ServeMux, b Backend) {
	cb, ok := b.(CloudFolders)
	for _, act := range []string{"rename", "switch"} {
		mux.HandleFunc("POST /v1/pairs/{name}/cloud-folder/"+act, func(w http.ResponseWriter, r *http.Request) {
			if !ok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot change the cloud folder")
				return
			}
			var req api.CloudFolderRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Name == "" {
				writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"name"}: the folder name in the cloud`)
				return
			}
			f := cb.CloudFolderRename
			if act == "switch" {
				f = cb.CloudFolderSwitch
			}
			p, err := f(r.Context(), r.PathValue("name"), req.Name)
			if err != nil {
				writeErr(w, err)
				return
			}
			p.Normalize()
			writeJSON(w, http.StatusOK, p)
		})
	}
}

// readCheckRequest reads the optional body {"mode"} of a check call.
func readCheckRequest(w http.ResponseWriter, r *http.Request) (api.CheckRequest, bool) {
	var req api.CheckRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"mode"} ("full" or "quick") or empty`)
		return req, false
	}
	return req, true
}

// Version is reported by /v1/health; the daemon sets it before Serve.
var Version = "dev"

func notFound(name string) error { return fmt.Errorf("%w: there is no pair %q", api.ErrNotFound, name) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, api.Error{Error: api.ErrorBody{Code: code, Message: msg}})
}

// writeErr maps a Backend error to an API answer.
func writeErr(w http.ResponseWriter, err error) {
	var ae *api.APIError // a code without a sentinel of its own
	if errors.As(err, &ae) {
		writeError(w, ae.HTTPStatus, ae.Code, ae.Message)
		return
	}
	switch {
	case errors.Is(err, api.ErrNotFound):
		writeError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
	case errors.Is(err, api.ErrExists):
		writeError(w, http.StatusConflict, api.CodeExists, err.Error())
	case errors.Is(err, api.ErrProtected):
		writeError(w, http.StatusConflict, api.CodeProtected, err.Error())
	case errors.Is(err, api.ErrConflict):
		writeError(w, http.StatusConflict, api.CodeConflict, err.Error())
	case errors.Is(err, api.ErrBadRequest):
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
	case errors.Is(err, api.ErrRenameUnsupported):
		writeError(w, http.StatusConflict, api.CodeRenameUnsupported, err.Error())
	case errors.Is(err, api.ErrAuthRequired):
		writeError(w, http.StatusUnauthorized, api.CodeAuthRequired, err.Error())
	case errors.Is(err, api.ErrKeyringLocked):
		writeError(w, http.StatusServiceUnavailable, api.CodeKeyringLocked, err.Error())
	case errors.Is(err, api.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, api.CodeUnavailable, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
	}
}

// api.Event stream timing.
const (
	heartbeat    = 15 * time.Second
	writeTimeout = 10 * time.Second
)

// serveEvents streams newline-delimited JSON: one "state" event per pair,
// the buffered events after ?since=, then live events. A subscriber that
// cannot keep up is dropped by the hub; a client that stops reading is cut
// off by the write deadline.
func serveEvents(w http.ResponseWriter, r *http.Request, b Backend) {
	since := int64(-1)
	if v := r.URL.Query().Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "since must be a whole number")
			return
		}
		since = n
	}
	hub := b.Events()
	replay, live, cancel := hub.Subscribe(since)
	defer cancel()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	send := func(write func() error) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		return write() == nil && rc.Flush() == nil
	}
	sendEvent := func(ev api.Event) bool { return send(func() error { return enc.Encode(ev) }) }
	if !send(func() error { return nil }) { // flush the headers
		return
	}
	for _, p := range b.Status().Pairs {
		p.Normalize()
		data, _ := json.Marshal(p)
		if !sendEvent(api.Event{Seq: hub.Seq(), Time: time.Now().UTC(), Pair: p.Name, Kind: "state", Data: data}) {
			return
		}
	}
	for _, ev := range replay {
		if !sendEvent(ev) {
			return
		}
	}
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-live:
			if !ok || !sendEvent(ev) {
				return
			}
		case <-tick.C:
			if !send(func() error { _, err := w.Write([]byte("\n")); return err }) {
				return
			}
		}
	}
}

// registerCloudList registers GET cloud/list (docs/API.md). It only reads and
// takes no sync lock.
func registerCloudList(mux *http.ServeMux, b Backend) {
	cb, ok := b.(CloudBrowser)
	mux.HandleFunc("GET /v1/pairs/{name}/cloud/list", func(w http.ResponseWriter, r *http.Request) {
		if !ok {
			writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot list the cloud drive")
			return
		}
		path := r.URL.Query().Get("path")
		if err := api.CheckCloudPath(path); err != nil {
			writeErr(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		l, err := cb.CloudList(ctx, r.PathValue("name"), path)
		if err != nil {
			writeErr(w, err)
			return
		}
		if l.Entries == nil {
			l.Entries = []api.CloudEntry{}
		}
		writeJSON(w, http.StatusOK, l)
	})
}
