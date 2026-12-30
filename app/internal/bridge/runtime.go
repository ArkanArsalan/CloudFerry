package bridge

import (
	"os"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// DefaultRuntimeDir uses the real environment.
func DefaultRuntimeDir() string {
	home, _ := os.UserHomeDir()
	return RuntimeDir(os.Getenv, home)
}

// SocketPath is the daemon socket inside the runtime directory; "" without one.
func SocketPath(runtimeDir string) string {
	if runtimeDir == "" {
		return "" // not a socket in the current folder
	}
	return api.SocketPath(runtimeDir)
}
