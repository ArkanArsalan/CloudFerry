//go:build !windows

package config

// The tests write local paths in the Unix form. On Windows these helpers turn
// them into paths of that system, so that every folder rule is tested there too.

// native is p as a path of this system.
func native(p string) string { return p }

// nativeTOML is a config text with the local paths of this system.
func nativeTOML(s string) []byte { return []byte(s) }

// unix turns the paths of this system in s back into the Unix form.
func unix(s string) string { return s }

// canDenyRead reports whether a file mode can take read access away.
const canDenyRead = true
