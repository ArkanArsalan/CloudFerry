package bridge

import "testing"

// The app and the daemon must find the same socket. The daemon's rule is in
// internal/platform/windows, which this module does not vendor: these cases and
// values are those of its TestDirs.
func TestWindowsRuntimeDirIsTheDaemons(t *testing.T) {
	const def = `C:\Users\Ann\AppData\Local\CloudFerry\run`
	for _, tt := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"defaults", nil, def},
		{"runtime dir", map[string]string{"XDG_RUNTIME_DIR": `D:\r`, "XDG_STATE_HOME": `D:\s`}, `D:\r\cloudferry`},
		{"the socket follows a moved state folder", map[string]string{"XDG_STATE_HOME": `D:\s`}, `D:\s\cloudferry\run`},
		{"relative XDG values are ignored", map[string]string{"XDG_RUNTIME_DIR": ".", "XDG_STATE_HOME": `\state`}, def},
	} {
		env := map[string]string{"LOCALAPPDATA": `C:\Users\Ann\AppData\Local`}
		for k, v := range tt.env {
			env[k] = v
		}
		if got := RuntimeDir(func(k string) string { return env[k] }, `C:\Users\Ann`); got != tt.want {
			t.Errorf("%s: got %q want %q", tt.name, got, tt.want)
		}
	}
}

func TestWindowsRuntimeDirWithoutLocalAppData(t *testing.T) {
	got := RuntimeDir(func(string) string { return "" }, `C:\Users\Ann`)
	if got != "" || SocketPath(got) != "" {
		t.Errorf("got %q, socket %q: a relative socket would be looked for in the current folder", got, SocketPath(got))
	}
}

func TestWindowsStateDirIsTheDaemons(t *testing.T) {
	for want, env := range map[string]map[string]string{
		`C:\l\CloudFerry\state`: {"LOCALAPPDATA": `C:\l`, "XDG_STATE_HOME": "relative"},
		`D:\s\cloudferry`:       {"LOCALAPPDATA": `C:\l`, "XDG_STATE_HOME": `D:\s`},
		"":                      {},
	} {
		if got := StateDir(func(k string) string { return env[k] }); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}
