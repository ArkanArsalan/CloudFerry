package engine

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// ShortcutNames are the folder shortcuts that Windows keeps, hidden, in the
// Documents folder for old programs. rclone does not see them but writes
// through them, so a link of a folder that holds one leaves these names out on
// both sides.
func ShortcutNames() []string { return []string{"My Music", "My Pictures", "My Videos"} }

// ShortcutRules are the filters file lines that leave ShortcutNames out: at the
// top of the synced folder only, in any spelling.
func ShortcutRules() []byte {
	var b bytes.Buffer
	for _, n := range ShortcutNames() {
		fmt.Fprintf(&b, "- /{{(?i)%s}}\n- /{{(?i)%[1]s}}/**\n", n)
	}
	return b.Bytes()
}

// IsShortcutRule reports whether a line of a filters file is one of ShortcutRules.
func IsShortcutRule(line string) bool {
	return slices.Contains(strings.Split(strings.TrimRight(string(ShortcutRules()), "\n"), "\n"), line)
}

// HasShortcutRules reports whether a filters file starts with ShortcutRules.
// Only there do they keep rclone out of the folders of these names: it works
// out from the rules, in their order, which folders to enter, and the rule that
// lets the marker file through lets every folder in.
func HasShortcutRules(filters []byte) bool { return bytes.HasPrefix(filters, ShortcutRules()) }

// AddShortcutRules returns filters with ShortcutRules at the start, unless they
// are there already.
func AddShortcutRules(filters []byte) []byte {
	if HasShortcutRules(filters) {
		return filters
	}
	return append(ShortcutRules(), filters...)
}

// KeepShortcutRules is content, a rewrite of the filters file old for the same
// link, with the rules that the first link added to old.
func KeepShortcutRules(content, old []byte) []byte {
	if !HasShortcutRules(old) {
		return content
	}
	return AddShortcutRules(content)
}

// WithoutShortcuts takes out of mounts the shortcuts named that lie directly in
// local. Call it only for a link whose filters leave them out.
func WithoutShortcuts(mounts []string, local string, names []string) []string {
	return slices.DeleteFunc(mounts, func(m string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(m, filepath.Join(local, n)) })
	})
}
