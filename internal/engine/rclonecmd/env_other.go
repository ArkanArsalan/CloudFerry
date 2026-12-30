//go:build !windows

package rclonecmd

// envName is the name of an environment variable as buildEnv compares it.
func envName(name string) string { return name }

// systemVars are what the system itself needs in a child's environment.
var systemVars map[string]bool
