//go:build !windows

package bridge

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureDaemonStartsUnitOnceWhenPingFails(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "none.sock"), &rec{})
	var calls []string
	EnsureDaemon(s, func(_ context.Context, name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return errors.New("unit not found") // must be ignored
	})
	if len(calls) != 1 || calls[0] != "systemctl --user start cloudferry.service" {
		t.Fatalf("calls = %q", calls)
	}
}

func TestEnsureDaemonLeavesRunningDaemonAlone(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("{}"))
	})}
	go srv.Serve(ln)
	defer srv.Close()
	s := New(sock, &rec{})
	EnsureDaemon(s, func(context.Context, string, ...string) error {
		t.Error("runner called although the daemon answers")
		return nil
	})
}
