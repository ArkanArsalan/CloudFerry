package rclonecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func TestClassifyFailure(t *testing.T) {
	const pre = "2026/12/10 10:00:00 ERROR : "
	for _, text := range []string{
		"maybe token expired", "empty token found", "oauth2: \"invalid_grant\"", "couldn't fetch token",
		"InvalidAuthenticationToken: x", "AADSTS70008: expired", "didn't find section in config file",
		"HTTP error: status code 421", "421 Misdirected Request",
		// matched before Offline
		"couldn't fetch token: dial tcp: i/o timeout",
	} {
		if out, _ := ClassifyFailure(1, pre+text); out != engine.AuthRequired {
			t.Errorf("%q: %v, want AuthRequired", text, out)
		}
	}
	for text, want := range map[string]engine.Outcome{
		pre + "403 Forbidden":                                                        engine.Fatal,
		pre + "dial tcp: no such host":                                               engine.Fatal,
		"CRITICAL: password command failed: exit 1":                                  engine.Fatal, // not a config load line
		"CRITICAL: Failed to load config file: unable to decrypt configuration":      engine.KeyUnavailable,
		"cloudferry: rclone config key missing (keyring works)":                      engine.KeyMissing,
		`{"level":"error","msg":"invalid_grant: failed","object":"a.txt"}`:           engine.AuthRequired,
		`{"level":"error","msg":"aadsts.txt: failed to open","object":"aadsts.txt"}`: engine.Fatal,
	} {
		if out, _ := ClassifyFailure(1, text); out != want {
			t.Errorf("%q: %v, want %v", text, out, want)
		}
	}
}

// SAFETY: a shell script stands in for rclone.
func TestNonBisyncCallsReturnAuthError(t *testing.T) {
	script := filepath.Join(t.TempDir(), "rclone")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'ERROR : invalid_grant' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := &Runner{RclonePath: script}
	ctx := context.Background()
	calls := map[string]func() error{
		"ListEntries": func() error { _, err := r.ListEntries(ctx, "fake:a"); return err },
		"ListDirs":    func() error { _, err := r.ListDirs(ctx, "fake:a"); return err },
		"DirSize":     func() error { _, err := r.DirSize(ctx, "fake:a"); return err },
		"ListNames":   func() error { _, err := r.ListNames(ctx, "fake:a"); return err },
		"CanDirMove":  func() error { _, err := r.CanDirMove(ctx, "fake:"); return err },
		"MoveDir":     func() error { return r.MoveDir(ctx, "fake:a", "fake:b") },
		"MakeDir":     func() error { return r.MakeDir(ctx, "fake:a") },
	}
	for name, call := range calls {
		var ae *engine.AuthError
		if err := call(); !errors.Is(err, engine.ErrAuth) || errors.Is(err, engine.ErrKeyLocked) || !errors.As(err, &ae) {
			t.Errorf("%s: %v, want an auth error", name, err)
		}
	}
}
