package ipc

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

type statusBackend struct{ *fakeBackend }

func (statusBackend) FileStatus(paths []string) []api.FileState {
	out := make([]api.FileState, len(paths))
	for i, p := range paths {
		out[i] = api.FileState{Path: p, State: "synced"}
	}
	return out
}

// abs is p as this system writes an absolute path.
func abs(p string) string {
	if runtime.GOOS == "windows" {
		return "C:" + filepath.FromSlash(p)
	}
	return p
}

func TestFileStatusEndpoint(t *testing.T) {
	c := &api.Client{SocketPath: api.SocketPath(t.TempDir())}
	start(t, c.SocketPath, statusBackend{newFake()})

	got, err := c.FileStatus([]string{abs("/b/2"), abs("/a/1")})
	if err != nil || len(got) != 2 || got[0].Path != abs("/b/2") || got[1].Path != abs("/a/1") || got[0].State != "synced" {
		t.Fatalf("answer = %+v, %v", got, err)
	}
	if got, err := c.FileStatus(nil); err != nil || len(got) != 0 {
		t.Errorf("no paths: %+v, %v", got, err)
	}
	var ae *api.APIError
	if _, err := c.FileStatus([]string{"relative/x"}); !errors.As(err, &ae) || ae.HTTPStatus != 400 {
		t.Errorf("relative path: %v", err)
	}
	many := make([]string, api.MaxFileStatusPaths+1)
	for i := range many {
		many[i] = abs(fmt.Sprintf("/f/%d", i))
	}
	if _, err := c.FileStatus(many); !errors.As(err, &ae) || ae.HTTPStatus != 400 {
		t.Errorf("1001 paths: %v", err)
	}
	if got, err := c.FileStatus(many[:api.MaxFileStatusPaths]); err != nil || len(got) != api.MaxFileStatusPaths {
		t.Errorf("1000 paths: %d, %v", len(got), err)
	}
}
