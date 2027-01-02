//go:build !windows

package main

import (
	"context"
	"io"
)

// Stopping and finding the daemon is systemd's job here; Windows has no such
// service and does it itself (stop_windows.go).

// keepUninstalled does nothing: a daemon start cannot enable a removed unit.
func keepUninstalled() error { return nil }

func stopContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return ctx, func() {}
}

func markDaemon(string) (release func(), err error) { return func() {}, nil }

func systemService([]string, io.Writer, io.Writer) (code int, done bool) { return 0, false }

func serviceRunning(io.Writer) {}
