package linux

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func TestQADirsVariants(t *testing.T) {
	def := platform.Dirs{Home: "/home/u", Config: "/home/u/.config/cloudferry", State: "/home/u/.local/state/cloudferry",
		Data: "/home/u/.local/share/cloudferry", Runtime: "/home/u/.local/state/cloudferry/run"}
	tests := []struct {
		name    string
		env     map[string]string
		want    platform.Dirs
		wantErr bool
	}{
		{"empty XDG values", map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "", "XDG_STATE_HOME": "", "XDG_DATA_HOME": "", "XDG_RUNTIME_DIR": ""}, def, false},
		{"trailing slashes", map[string]string{"HOME": "/home/u/", "XDG_CONFIG_HOME": "/c/", "XDG_STATE_HOME": "/s//", "XDG_DATA_HOME": "/d/./", "XDG_RUNTIME_DIR": "/r/"},
			platform.Dirs{Home: "/home/u", Config: "/c/cloudferry", State: "/s/cloudferry", Data: "/d/cloudferry", Runtime: "/r/cloudferry"}, false},
		{"uncleaned HOME", map[string]string{"HOME": "/home/x/../u"}, def, false},
		{"only config set", map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/c"},
			platform.Dirs{Home: "/home/u", Config: "/c/cloudferry", State: def.State, Data: def.Data, Runtime: def.Runtime}, false},
		{"runtime unset, state overridden", map[string]string{"HOME": "/home/u", "XDG_STATE_HOME": "/s"},
			platform.Dirs{Home: "/home/u", Config: def.Config, State: "/s/cloudferry", Data: def.Data, Runtime: "/s/cloudferry/run"}, false},
		{"HOME is root", map[string]string{"HOME": "/"},
			platform.Dirs{Home: "/", Config: "/.config/cloudferry", State: "/.local/state/cloudferry", Data: "/.local/share/cloudferry", Runtime: "/.local/state/cloudferry/run"}, false},
		{"HOME whitespace", map[string]string{"HOME": " "}, platform.Dirs{}, true},
		{"HOME dot", map[string]string{"HOME": "."}, platform.Dirs{}, true},
		{"HOME tilde", map[string]string{"HOME": "~"}, platform.Dirs{}, true},
		{"XDG tilde ignored", map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "~/.cfg"}, def, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Dirs(env(tt.env))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err=%v wantErr=%v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// Dirs must not create anything, even when HOME and XDG point into a temp dir.
func TestQADirsCreatesNothing(t *testing.T) {
	root := t.TempDir()
	m := map[string]string{"HOME": root, "XDG_CONFIG_HOME": filepath.Join(root, "c"), "XDG_STATE_HOME": filepath.Join(root, "s"),
		"XDG_DATA_HOME": filepath.Join(root, "d"), "XDG_RUNTIME_DIR": filepath.Join(root, "r")}
	d, err := Dirs(env(m))
	if err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(root)
	if len(ents) != 0 {
		t.Errorf("Dirs created %v", ents)
	}
	for _, p := range []string{d.Config, d.State, d.Data, d.Runtime} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s exists", p)
		}
	}
}

// Dirs must only read the vars it documents.
func TestQADirsReadsOnlyKnownVars(t *testing.T) {
	seen := map[string]bool{}
	_, _ = Dirs(func(k string) string { seen[k] = true; return map[string]string{"HOME": "/h"}[k] })
	for k := range seen {
		switch k {
		case "HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR":
		default:
			t.Errorf("unexpected env var read: %s", k)
		}
	}
}
