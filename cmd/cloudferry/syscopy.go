package main

import "os"

// Copies installed system-wide by the RPM (FR-32). "service install" and
// "integration install" write per-user copies; when a system copy exists the
// per-user one is not needed and would only shadow or double it. Variables so
// tests can point them elsewhere.
var (
	systemUnitPaths = []string{
		"/usr/lib/systemd/user/cloudferry.service",
		"/usr/local/lib/systemd/user/cloudferry.service",
		"/etc/systemd/user/cloudferry.service",
	}
	systemNautilusPaths = []string{
		"/usr/share/nautilus-python/extensions/cloudferry_nautilus.py",
		"/usr/local/share/nautilus-python/extensions/cloudferry_nautilus.py",
	}
)

// firstExisting returns the first path that exists, or "".
func firstExisting(paths []string) string {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
