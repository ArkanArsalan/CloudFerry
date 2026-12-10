package ipc

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// Startup is the part of the API for starting the daemon at login (FR-42). A
// Backend that does not implement it answers 501 unavailable.
type Startup interface {
	Startup() api.Startup
	// SetStartup saves and applies the choice; an error means it was not saved.
	SetStartup(on bool) (api.Startup, error)
}

func registerStartup(mux *http.ServeMux, b Backend) {
	sb, ok := b.(Startup)
	handle := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !ok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot change what starts at login")
				return
			}
			f(w, r)
		})
	}
	handle("GET /v1/startup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, sb.Startup())
	})
	handle("PUT /v1/startup", func(w http.ResponseWriter, r *http.Request) {
		// A pointer: a body without the field must not read as "off".
		var req struct {
			StartAtLogin *bool `json:"start_at_login"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || req.StartAtLogin == nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, `the body must be {"start_at_login": true or false}`)
			return
		}
		st, err := sb.SetStartup(*req.StartAtLogin)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	})
}
