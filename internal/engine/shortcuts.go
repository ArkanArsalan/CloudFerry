package engine

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Windows keeps hidden shortcuts to the user's Music, Pictures and Videos in the
// Documents folder for old programs ("My Music", translated in other
// languages). rclone does not see them but writes through them, so the link of a
// folder that holds some leaves their names out on both sides. The filters file
// of the link starts with two lines for each name, quoted:
//
//	- /{{(?i)<name>}}
//	- /{{(?i)<name>}}/**
//
// Only there do they keep rclone out of the folders: it works out from the
// rules, in their order, which folders to enter, and the rule that lets the
// marker file through lets every folder in.

const (
	ruleStart = "- /{{(?i)" // anchored to the top, in any spelling
	ruleEnd   = "}}"
)

// SetShortcutRules is filters with the rules for names at its start, in place of
// those that are there.
func SetShortcutRules(filters []byte, names []string) []byte {
	var b bytes.Buffer
	for _, n := range names {
		rule := ruleStart + regexp.QuoteMeta(n) + ruleEnd
		b.WriteString(rule + "\n" + rule + "/**\n")
	}
	_, rest := shortcutBlock(filters)
	return append(b.Bytes(), rest...)
}

// ShortcutRuleNames are the names that a filters file leaves out as shortcuts.
func ShortcutRuleNames(filters []byte) []string {
	names, _ := shortcutBlock(filters)
	return names
}

// shortcutBlock splits filters into the names of the complete pairs of rules at
// its start and what follows them.
func shortcutBlock(filters []byte) (names []string, rest []byte) {
	rest = filters
	for {
		first, after, _ := bytes.Cut(rest, []byte("\n"))
		second, after, whole := bytes.Cut(after, []byte("\n"))
		name, ok := ruleName(string(first))
		if !whole || !ok || string(second) != string(first)+"/**" {
			return names, rest
		}
		names, rest = append(names, name), after
	}
}

// ruleName is the name in the first line of a pair of rules.
func ruleName(line string) (string, bool) {
	quoted, ok := strings.CutPrefix(line, ruleStart)
	if !ok {
		return "", false
	}
	if quoted, ok = strings.CutSuffix(quoted, ruleEnd); !ok {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(quoted); i++ {
		if quoted[i] == '\\' && i+1 < len(quoted) {
			i++
		}
		b.WriteByte(quoted[i])
	}
	name := b.String()
	return name, name != "" && !strings.ContainsAny(name, `/\`) && regexp.QuoteMeta(name) == quoted
}

// KeepShortcutRules is content, a rewrite of the filters file old for the same
// link, with the rules that the first link added to old.
func KeepShortcutRules(content, old []byte) []byte {
	if names := ShortcutRuleNames(old); len(names) > 0 {
		return SetShortcutRules(content, names)
	}
	return content
}

// ShortcutsAmong are those of mounts that lie directly in local and carry one of
// names, in any spelling.
func ShortcutsAmong(mounts []string, local string, names []string) []string {
	return slices.DeleteFunc(slices.Clone(mounts), func(m string) bool {
		return !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(m, filepath.Join(local, n)) })
	})
}

// WithoutShortcuts is mounts without the shortcuts that do not stop a sync:
// those that are shortcuts of Windows in local now (found) and that the filters
// of the link leave out (ruled).
func WithoutShortcuts(mounts []string, local string, found, ruled []string) []string {
	out := ShortcutsAmong(ShortcutsAmong(mounts, local, found), local, ruled)
	return slices.DeleteFunc(slices.Clone(mounts), func(m string) bool { return slices.Contains(out, m) })
}

// What to do about a shortcut that the first sync of a folder did not leave out.
const (
	RemedyFolder = "switch the folder off and on again, then press Sync now"
	RemedyPair   = `give the pair a new name in the config file and run "cloudferry link" with that name (this deletes nothing), then restart CloudFerry`
	remedyEither = `switch the folder off and on again; a pair without folder switches needs a new name in the config file and "cloudferry link" with that name`
)

// LaterShortcuts says that shortcuts of Windows which the first sync of a folder
// did not leave out stop it, and what to do.
func LaterShortcuts(later []string, remedy string) string {
	what := "is a shortcut of Windows"
	if len(later) > 1 {
		what = "are shortcuts of Windows"
	}
	return fmt.Sprintf("%s %s that the first sync of this folder did not leave out: %s", strings.Join(later, ", "), what, remedy)
}
