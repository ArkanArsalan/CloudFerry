package engine

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestShortcutRules(t *testing.T) {
	names := []string{"Eigene Musik", "Musik (alt).v1 [x]"}
	want := "- /{{(?i)Eigene Musik}}\n- /{{(?i)Eigene Musik}}/**\n" +
		`- /{{(?i)Musik \(alt\)\.v1 \[x\]}}` + "\n" + `- /{{(?i)Musik \(alt\)\.v1 \[x\]}}/**` + "\n"
	if got := string(SetShortcutRules(nil, names)); got != want {
		t.Fatalf("rules:\n%s", got)
	}
	// Before the other lines: after the marker's rule they would not keep
	// rclone out of the folders.
	got := SetShortcutRules([]byte("+ .cloudferry-marker\n- *.tmp\n"), names)
	if string(got) != want+"+ .cloudferry-marker\n- *.tmp\n" {
		t.Fatalf("added:\n%q", got)
	}
	if n := ShortcutRuleNames(got); !slices.Equal(n, names) {
		t.Fatalf("names: %q", n)
	}
	if again := SetShortcutRules(got, names); string(again) != string(got) {
		t.Fatalf("added twice:\n%s", again)
	}
	// Other names take the place of the old ones, none take them away.
	other := SetShortcutRules(got, []string{"Ma musique"})
	if string(other) != "- /{{(?i)Ma musique}}\n- /{{(?i)Ma musique}}/**\n+ .cloudferry-marker\n- *.tmp\n" {
		t.Fatalf("replaced:\n%q", other)
	}
	if none := SetShortcutRules(got, nil); string(none) != "+ .cloudferry-marker\n- *.tmp\n" {
		t.Fatalf("taken out:\n%q", none)
	}
}

// Only a leading block of complete pairs of exactly this shape counts.
func TestShortcutRuleNamesIsStrict(t *testing.T) {
	pair := "- /{{(?i)My Music}}\n- /{{(?i)My Music}}/**\n"
	for name, c := range map[string]struct {
		filters string
		want    []string
	}{
		"a pair":                     {pair + "- *.tmp\n", []string{"My Music"}},
		"a pair, then half a pair":   {pair + "- /{{(?i)My Videos}}\n- *.tmp\n", []string{"My Music"}},
		"an empty file":              {"", nil},
		"after another line":         {"+ .cloudferry-marker\n" + pair, nil},
		"the first line alone":       {"- /{{(?i)My Music}}\n- *.tmp\n", nil},
		"the lines of two names":     {"- /{{(?i)My Music}}\n- /{{(?i)My Videos}}/**\n", nil},
		"an unfinished second line":  {"- /{{(?i)My Music}}\n- /{{(?i)My Music}}/**", nil},
		"a second line that goes on": {"- /{{(?i)My Music}}\n- /{{(?i)My Music}}/**x\n", nil},
		"a dot that is not quoted":   {"- /{{(?i)My.Music}}\n- /{{(?i)My.Music}}/**\n", nil},
		"a pattern, not a name":      {"- /{{(?i)My Music|Other}}\n- /{{(?i)My Music|Other}}/**\n", nil},
		"an empty name":              {"- /{{(?i)}}\n- /{{(?i)}}/**\n", nil},
		"a path":                     {"- /{{(?i)a/b}}\n- /{{(?i)a/b}}/**\n", nil},
		"capitals that count":        {"- /{{My Music}}\n- /{{My Music}}/**\n", nil},
		"not anchored to the top":    {"- {{(?i)My Music}}\n- {{(?i)My Music}}/**\n", nil},
		"an include":                 {"+ /{{(?i)My Music}}\n+ /{{(?i)My Music}}/**\n", nil},
		"a plain rule":               {"- /My Music\n- /My Music/**\n", nil},
		"a Windows line end":         {"- /{{(?i)My Music}}\r\n- /{{(?i)My Music}}/**\r\n", nil},
	} {
		if got := ShortcutRuleNames([]byte(c.filters)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A rewrite for the same link keeps what its first link added.
func TestKeepShortcutRules(t *testing.T) {
	old := SetShortcutRules([]byte("- *.old\n"), []string{"Mes vidéos"})
	got := KeepShortcutRules([]byte("- *.new\n"), old)
	if !slices.Equal(ShortcutRuleNames(got), []string{"Mes vidéos"}) || !strings.HasSuffix(string(got), "/**\n- *.new\n") || strings.Contains(string(got), "old") {
		t.Fatalf("kept:\n%s", got)
	}
	if got := KeepShortcutRules([]byte("- *.new\n"), []byte("- *.old\n")); string(got) != "- *.new\n" {
		t.Fatalf("nothing to keep:\n%s", got)
	}
	if got := KeepShortcutRules([]byte("- *.new\n"), nil); string(got) != "- *.new\n" {
		t.Fatalf("no old file:\n%s", got)
	}
}

// Only a shortcut directly in the folder, found there now and named in the
// filters, is taken out of the mount list.
func TestWithoutShortcuts(t *testing.T) {
	root := filepath.FromSlash("/h/Documents")
	mounts := []string{
		filepath.Join(root, "my music"), // the file system may spell it either way
		filepath.Join(root, "Eigene Bilder"),
		filepath.Join(root, "Backup"),
		filepath.Join(root, "sub", "My Music"),
	}
	found := []string{"My Music", "Eigene Bilder"}
	ruled := []string{"MY MUSIC", "Backup"}
	got := WithoutShortcuts(mounts, root, found, ruled)
	if !slices.Equal(got, mounts[1:]) {
		t.Fatalf("left: %v", got)
	}
	if len(mounts) != 4 || mounts[0] != filepath.Join(root, "my music") {
		t.Fatalf("the list was changed in place: %v", mounts)
	}
	if got := WithoutShortcuts(mounts, root, nil, ruled); !slices.Equal(got, mounts) {
		t.Fatalf("nothing found: %v", got)
	}
	if got := ShortcutsAmong(mounts, root, found); !slices.Equal(got, mounts[:2]) {
		t.Fatalf("among: %v", got)
	}
}

// A shortcut that the first sync did not see says what to do.
func TestLaterShortcutText(t *testing.T) {
	err := &InnerMountError{Mounts: []string{"/d/Other", "/d/Meine Musik"}, Later: []string{"/d/Meine Musik"}}
	if !errors.Is(err, ErrInnerMount) {
		t.Fatal("it is not ErrInnerMount")
	}
	s := err.Error()
	for _, want := range []string{"/d/Other", "/d/Meine Musik is a shortcut of Windows that the first sync", "switch the folder off and on again", "a new name in the config file"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q does not say %q", s, want)
		}
	}
	if s := (&InnerMountError{Mounts: []string{"/d/Other"}}).Error(); strings.Contains(s, "Windows") {
		t.Errorf("another mount: %q", s)
	}
	two := LaterShortcuts([]string{"a", "b"}, "do this")
	if two != "a, b are shortcuts of Windows that the first sync of this folder did not leave out: do this" {
		t.Errorf("two: %q", two)
	}
}
