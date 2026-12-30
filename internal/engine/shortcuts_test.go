package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestShortcutRules(t *testing.T) {
	want := "- /{{(?i)My Music}}\n- /{{(?i)My Music}}/**\n" +
		"- /{{(?i)My Pictures}}\n- /{{(?i)My Pictures}}/**\n" +
		"- /{{(?i)My Videos}}\n- /{{(?i)My Videos}}/**\n"
	if got := string(AddShortcutRules(nil)); got != want {
		t.Fatalf("rules:\n%s", got)
	}
	// Before the other lines: after the marker's rule they would not keep
	// rclone out of the folders.
	got := AddShortcutRules([]byte("+ .cloudferry-marker\n- *.tmp\n"))
	if string(got) != want+"+ .cloudferry-marker\n- *.tmp\n" {
		t.Fatalf("added:\n%q", got)
	}
	if !HasShortcutRules(got) || HasShortcutRules([]byte("- *.tmp\n- /My Music\n")) || HasShortcutRules([]byte("+ .cloudferry-marker\n"+want)) {
		t.Fatal("HasShortcutRules")
	}
	if again := AddShortcutRules(got); string(again) != string(got) {
		t.Fatalf("added twice:\n%s", again)
	}
	for _, line := range strings.Split(strings.TrimSpace(want), "\n") {
		if !IsShortcutRule(line) {
			t.Errorf("%q is one of the rules", line)
		}
	}
	for _, line := range []string{"", "- *.tmp", "- /{{(?i)My Music}}/*", "+ .cloudferry-marker", "- /{{(?i)My Music}}/**x"} {
		if IsShortcutRule(line) {
			t.Errorf("%q is not one of the rules", line)
		}
	}
}

// A rewrite for the same link keeps what its first link added.
func TestKeepShortcutRules(t *testing.T) {
	old := AddShortcutRules([]byte("- *.old\n"))
	got := KeepShortcutRules([]byte("- *.new\n"), old)
	if !HasShortcutRules(got) || !strings.HasSuffix(string(got), "- *.new\n") || strings.Contains(string(got), "old") {
		t.Fatalf("kept:\n%s", got)
	}
	if got := KeepShortcutRules([]byte("- *.new\n"), []byte("- *.old\n")); string(got) != "- *.new\n" {
		t.Fatalf("nothing to keep:\n%s", got)
	}
	if got := KeepShortcutRules([]byte("- *.new\n"), nil); string(got) != "- *.new\n" {
		t.Fatalf("no old file:\n%s", got)
	}
}

// Only a shortcut directly in the folder is taken out of the mount list.
func TestWithoutShortcuts(t *testing.T) {
	root := filepath.FromSlash("/h/Documents")
	mounts := []string{
		filepath.Join(root, "my music"), // the file system may spell it either way
		filepath.Join(root, "My Videos"),
		filepath.Join(root, "sub", "My Music"),
		filepath.Join(root, "Other"),
	}
	got := WithoutShortcuts(slices.Clone(mounts), root, []string{"My Music", "My Pictures"})
	if !slices.Equal(got, mounts[1:]) {
		t.Fatalf("left: %v", got)
	}
	if got := WithoutShortcuts(slices.Clone(mounts), root, nil); !slices.Equal(got, mounts) {
		t.Fatalf("no shortcuts: %v", got)
	}
}
