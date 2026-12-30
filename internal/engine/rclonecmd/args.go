package rclonecmd

import (
	"strconv"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// Args builds the rclone argument list for one bisync run. The order is
// fixed and pinned by a golden test (D-024). There is deliberately no way to
// express --resync here (invariant I1).
func Args(req engine.Request, trashDir string, rcloneConfig string) []string {
	a := []string{
		"bisync", req.Local, req.Dest,
		"--workdir", req.WorkDir,
		"--conflict-resolve", "newer",
		"--conflict-loser", "num",
		"--conflict-suffix", "conflict",
		"--suffix-keep-extension",
		"--max-delete", strconv.Itoa(req.MaxDeletePercent),
		"--check-access",
		"--check-filename", MarkerName,
		"--backup-dir1", trashDir,
		"--resilient",
		"--recover",
		"--create-empty-src-dirs",
		"--compare", "size,modtime",
		"--filters-file", req.FiltersFile,
		"--use-json-log", "-v",
		"--stats", "1s",
	}
	if rcloneConfig != "" {
		a = append(a, "--config", rcloneConfig)
	}
	if req.ForceDeletes {
		a = append(a, "--force")
	}
	return a
}

// passVars are proxy and certificate variables, passed in both cases.
var passVars = map[string]bool{"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"ALL_PROXY": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true}

// IsSystemVar reports whether name is a variable that the system itself needs
// in a child's environment (only Windows has such).
func IsSystemVar(name string) bool { return systemVars[envName(name)] }

// buildEnv returns the child environment (D-024 item 3): only PATH, HOME,
// XDG_*, LANG, TZ, the proxy/certificate variables and DBUS_SESSION_BUS_ADDRESS
// (the password command reaches the secret service through it) are copied, and
// on Windows the variables of systemVars; every RCLONE_* variable is dropped.
func buildEnv(parent []string) []string {
	var env []string
	for _, kv := range parent {
		name, _, ok := strings.Cut(kv, "=")
		key := envName(name)
		if !ok || strings.HasPrefix(key, "RCLONE_") {
			continue
		}
		switch {
		case passVars[strings.ToUpper(name)],
			key == "PATH", key == "HOME", key == "LANG", key == "TZ",
			systemVars[key],
			strings.HasPrefix(key, "XDG_"):
			env = append(env, kv)
		}
	}
	return env
}
