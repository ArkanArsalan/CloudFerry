//go:build !windows

package config

func foldPath(p string) string { return p }

// checkPathForm refuses paths that this system reads in another way than
// their text says; there are none here.
func checkPathForm(string) error { return nil }
