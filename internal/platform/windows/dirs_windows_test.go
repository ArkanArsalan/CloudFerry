package windows

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func getenv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func userEnv(extra map[string]string) func(string) string {
	m := map[string]string{"USERPROFILE": `C:\Users\Ann`, "LOCALAPPDATA": `C:\Users\Ann\AppData\Local`}
	for k, v := range extra {
		m[k] = v
	}
	return getenv(m)
}

func TestDirs(t *testing.T) {
	const base = `C:\Users\Ann\AppData\Local\CloudFerry`
	def := platform.Dirs{Home: `C:\Users\Ann`, Config: base + `\config`, State: base + `\state`, Data: base + `\data`, Runtime: base + `\run`}
	for _, tt := range []struct {
		name string
		env  map[string]string
		want platform.Dirs
	}{
		{"defaults", nil, def},
		{"relative XDG values are ignored", map[string]string{"XDG_CONFIG_HOME": `cfg`, "XDG_STATE_HOME": `\state`, "XDG_DATA_HOME": `D:data`, "XDG_RUNTIME_DIR": "."}, def},
		{"absolute XDG values win", map[string]string{"XDG_CONFIG_HOME": `D:\c`, "XDG_STATE_HOME": `D:\s`, "XDG_DATA_HOME": `D:\d`, "XDG_RUNTIME_DIR": `D:\r`},
			platform.Dirs{Home: `C:\Users\Ann`, Config: `D:\c\cloudferry`, State: `D:\s\cloudferry`, Data: `D:\d\cloudferry`, Runtime: `D:\r\cloudferry`}},
		{"the socket follows a moved state folder", map[string]string{"XDG_STATE_HOME": `D:\s`},
			platform.Dirs{Home: def.Home, Config: def.Config, State: `D:\s\cloudferry`, Data: def.Data, Runtime: `D:\s\cloudferry\run`}},
	} {
		got, err := Dirs(userEnv(tt.env))
		if err != nil || got != tt.want {
			t.Errorf("%s: got %+v, %v\nwant %+v", tt.name, got, err, tt.want)
		}
	}
}

func TestDirsNeedsAbsoluteFolders(t *testing.T) {
	for _, name := range []string{"LOCALAPPDATA", "USERPROFILE"} {
		for _, v := range []string{"", "relative", `\no\drive`, "C:drive-relative"} {
			// Absolute XDG values do not make the missing folder unnecessary.
			env := userEnv(map[string]string{name: v, "XDG_CONFIG_HOME": `D:\c`, "XDG_STATE_HOME": `D:\s`, "XDG_DATA_HOME": `D:\d`, "XDG_RUNTIME_DIR": `D:\r`})
			if d, err := Dirs(env); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: got %+v, %v; want an error naming %s", name, v, d, err, name)
			}
		}
	}
}

// socketDir returns an XDG_RUNTIME_DIR value whose socket path has n bytes.
func socketDir(base string, n int) string {
	rest := n - len(base) - len(`\`) - len(`\cloudferry\daemon.sock`)
	return base + `\` + strings.Repeat("a", rest)
}

func TestDirsRefusesALongSocketPath(t *testing.T) {
	if _, err := Dirs(userEnv(map[string]string{"XDG_RUNTIME_DIR": socketDir(`C:\r`, 107)})); err != nil {
		t.Errorf("107 bytes: %v", err)
	}
	_, err := Dirs(userEnv(map[string]string{"XDG_RUNTIME_DIR": socketDir(`C:\r`, 108)}))
	if err == nil || !strings.Contains(err.Error(), "108 bytes") || !strings.Contains(err.Error(), "107") {
		t.Errorf("108 bytes: %v", err)
	}
	// Bytes, not characters: 2 bytes each.
	long := `C:\` + strings.Repeat("ü", 45)
	if _, err := Dirs(userEnv(map[string]string{"XDG_RUNTIME_DIR": long})); err == nil {
		t.Error("a path of 45 umlauts is longer than 107 bytes and passed")
	}
}

func shortTemp(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "cf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// The limit that Dirs enforces is the one the system has.
func TestSocketLimitOfTheSystem(t *testing.T) {
	d := shortTemp(t)
	for n, ok := range map[int]bool{107: true, 108: false} {
		path := filepath.Join(d, strings.Repeat("s", n-len(d)-1))
		ln, err := net.Listen("unix", path)
		if (err == nil) != ok {
			t.Errorf("listen on a path of %d bytes: %v", len(path), err)
		}
		if err == nil {
			ln.Close()
		}
	}
}

func TestSocketInAFolderWithSpacesAndUmlauts(t *testing.T) {
	d := filepath.Join(shortTemp(t), "Jürgen Müller")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(d, "daemon.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer ln.Close()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("the socket file is not at the path that was asked for: %v", err)
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	c.Close()
}
