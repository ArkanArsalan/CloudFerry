package ipc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// CloudFiles is the part of the API that runs the transfers of the Cloud tab
// (FR-45). A Backend that does not implement it answers 501.
type CloudFiles interface {
	CloudStartJob(ctx context.Context, name string, req api.CloudJobRequest) (api.CloudJob, error)
	CloudJobs(name string) ([]api.CloudJob, error)
	CloudCancelJob(name, id string) error
}

// CloudEditor is the part of the API that changes the cloud drive at the
// user's request (FR-45). A Backend that does not implement it answers 501.
type CloudEditor interface {
	CloudMkdir(ctx context.Context, name string, req api.CloudMkdirRequest) (api.CloudEntry, error)
	CloudRename(ctx context.Context, name string, req api.CloudRenameRequest) (api.CloudEntry, error)
	CloudMove(ctx context.Context, name string, req api.CloudMoveRequest) (api.CloudMoveResult, error)
	CloudDeletePreview(ctx context.Context, name string, req api.CloudDeletePreviewRequest) (api.CloudDeletePreview, error)
	// CloudDelete needs the token of a preview and works once.
	CloudDelete(ctx context.Context, name string, req api.CloudDeleteRequest) (api.CloudDeleteResult, error)
}

// CloudEdits is the part of the API for opened copies that go back to the cloud
// (FR-45). A Backend that does not implement it answers 501.
type CloudEdits interface {
	CloudEdits(ctx context.Context, name string) ([]api.CloudEdit, error)
	CloudUploadEdit(ctx context.Context, name, id string) (api.CloudJob, error)
	CloudDiscardEdit(name, id string) error
}

func registerCloudEdits(mux *http.ServeMux, b Backend) {
	eb, ok := b.(CloudEdits)
	handle := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !ok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot edit cloud files")
				return
			}
			f(w, r)
		})
	}
	handle("GET /v1/pairs/{name}/cloud/edits", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		l, err := eb.CloudEdits(ctx, r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, l)
	})
	handle("POST /v1/pairs/{name}/cloud/edits/{id}/upload", func(w http.ResponseWriter, r *http.Request) {
		j, err := eb.CloudUploadEdit(r.Context(), r.PathValue("name"), r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, j)
	})
	handle("DELETE /v1/pairs/{name}/cloud/edits/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := eb.CloudDiscardEdit(r.PathValue("name"), r.PathValue("id")); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct{}{})
	})
}

// cloudEdit serves one CloudEditor call: a JSON body in, JSON out.
func cloudEdit[Req, Res any](mux *http.ServeMux, action string, f func(context.Context, string, Req) (Res, error)) {
	mux.HandleFunc("POST /v1/pairs/{name}/cloud/"+action, func(w http.ResponseWriter, r *http.Request) {
		if f == nil {
			writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot change the cloud drive")
			return
		}
		var req Req
		if !readCloudBody(w, r, &req) {
			return
		}
		res, err := f(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

func registerCloudEditor(mux *http.ServeMux, b Backend) {
	var (
		mkdir   func(context.Context, string, api.CloudMkdirRequest) (api.CloudEntry, error)
		rename  func(context.Context, string, api.CloudRenameRequest) (api.CloudEntry, error)
		move    func(context.Context, string, api.CloudMoveRequest) (api.CloudMoveResult, error)
		preview func(context.Context, string, api.CloudDeletePreviewRequest) (api.CloudDeletePreview, error)
		del     func(context.Context, string, api.CloudDeleteRequest) (api.CloudDeleteResult, error)
	)
	if e, ok := b.(CloudEditor); ok {
		mkdir, rename, move, preview, del = e.CloudMkdir, e.CloudRename, e.CloudMove, e.CloudDeletePreview, e.CloudDelete
	}
	cloudEdit(mux, "mkdir", mkdir)
	cloudEdit(mux, "rename", rename)
	cloudEdit(mux, "move", move)
	cloudEdit(mux, "delete/preview", preview)
	cloudEdit(mux, "delete", del)
}

// readCloudBody reads the JSON body of a Cloud tab call.
func readCloudBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "the request body is not valid JSON")
		return false
	}
	return true
}

// registerCloudFiles adds the transfer endpoints (docs/API.md).
func registerCloudFiles(mux *http.ServeMux, b Backend) {
	cb, ok := b.(CloudFiles)
	handle := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !ok {
				writeError(w, http.StatusNotImplemented, api.CodeUnavailable, "this daemon cannot copy cloud files")
				return
			}
			f(w, r)
		})
	}
	handle("POST /v1/pairs/{name}/cloud/jobs", func(w http.ResponseWriter, r *http.Request) {
		var req api.CloudJobRequest
		if !readCloudBody(w, r, &req) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		j, err := cb.CloudStartJob(ctx, r.PathValue("name"), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, j)
	})
	handle("GET /v1/pairs/{name}/cloud/jobs", func(w http.ResponseWriter, r *http.Request) {
		l, err := cb.CloudJobs(r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if l == nil {
			l = []api.CloudJob{}
		}
		writeJSON(w, http.StatusOK, l)
	})
	handle("DELETE /v1/pairs/{name}/cloud/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := cb.CloudCancelJob(r.PathValue("name"), r.PathValue("id")); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct{}{})
	})
}
