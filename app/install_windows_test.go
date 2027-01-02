//go:build windows && smoke && installtest

// The installer, the Update button and the uninstaller, as a user meets them.
// CI runs it on a machine that is thrown away (.github/workflows/windows-installer.yml):
// it installs for the user who runs it and changes where Windows keeps that
// user's folders, to a profile with a space and an umlaut in its path. The cloud
// is a folder.
//
// CF_SETUP_OLD is an installer of version 0.0.1-rc1 whose app takes releases
// from this test (update_installtest.go); CF_SETUP_NEW is the installer that a
// release would publish, CF_NEW_VERSION its version.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/api"
)

const (
	oldVersion   = "0.0.1-rc1"
	appID        = `Software\Microsoft\Windows\CurrentVersion\Uninstall\{1BA1DCFF-CA40-4B61-876E-119D89C709C3}_is1`
	shellFolders = `Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders`
	runKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	menuKey      = `Software\Classes\Directory\shell\CloudFerry`
)

// programFiles are what an installation consists of, beside the uninstaller.
var programFiles = []string{"cloudferry-app.exe", "cloudferry.exe", "rclone.exe", "rclone-COPYING.txt", "LICENSE.txt", "THIRD-PARTY-LICENSES.md"}

type install struct {
	t                                    *testing.T
	dir, local, roaming, logs, startMenu string
	newVersion                           string
	client                               *api.Client
	setups                               int
}

// redirectFolders makes Windows keep the user's folders below profile, for the
// installer as for the programs, which read the environment.
func redirectFolders(t *testing.T, profile string) (local, roaming string) {
	t.Helper()
	local, roaming = filepath.Join(profile, "AppData", "Local"), filepath.Join(profile, "AppData", "Roaming")
	temp := filepath.Join(local, "Temp")
	programs := filepath.Join(roaming, "Microsoft", "Windows", "Start Menu", "Programs")
	for _, d := range []string{temp, programs} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, shellFolders, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Local AppData": local, "AppData": roaming, "Programs": programs} {
		old, _, err := k.GetStringValue(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := k.SetExpandStringValue(name, value); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = k.SetExpandStringValue(name, old) })
	}
	for name, value := range map[string]string{"USERPROFILE": profile, "LOCALAPPDATA": local, "APPDATA": roaming, "TEMP": temp, "TMP": temp,
		"XDG_CONFIG_HOME": "", "XDG_STATE_HOME": "", "XDG_DATA_HOME": "", "XDG_RUNTIME_DIR": ""} {
		t.Setenv(name, value)
	}
	return local, roaming
}

// run runs a program and returns what it wrote and its exit code.
func (i *install) run(exe string, args ...string) (string, int) {
	i.t.Helper()
	cmd := exec.Command(exe, args...)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		i.t.Fatalf("%s %q: %v", exe, args, err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// silent runs an installer or uninstaller without windows and returns its exit
// code and log.
func (i *install) silent(exe string) (int, string) {
	i.t.Helper()
	i.setups++
	log := filepath.Join(i.logs, fmt.Sprintf("%d-%s.log", i.setups, filepath.Base(exe)))
	_, code := i.run(exe, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/LOG="+log)
	b, _ := os.ReadFile(log)
	return code, string(b)
}

func (i *install) cli(args ...string) string {
	i.t.Helper()
	out, code := i.run(filepath.Join(i.dir, "cloudferry.exe"), args...)
	if code != 0 {
		i.t.Fatalf("cloudferry %q: exit %d: %s", args, code, out)
	}
	return out
}

// heldSetup runs a setup of version while another program holds its marker,
// update.pending, from the moment the setup has written it: for good, or until
// shortly after the last file is in place. Such a handle, as of a virus scanner,
// lets the file be read and written but not deleted.
func (i *install) heldSetup(setup, version string, moment bool) (int, string) {
	i.t.Helper()
	marker := filepath.Join(i.dir, "update.pending")
	if err := os.WriteFile(marker, []byte("cut off"), 0o600); err != nil {
		i.t.Fatal(err)
	}
	// A held program file keeps the setup trying to replace it until the marker is held.
	releaseProgram := i.hold(filepath.Join(i.dir, "rclone.exe"))
	ended, released := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(released)
		until := func(ok func() bool) bool {
			for limit := time.Now().Add(2 * time.Minute); time.Now().Before(limit); time.Sleep(20 * time.Millisecond) {
				if ok() {
					return true
				}
				select {
				case <-ended:
					return false
				default:
				}
			}
			return false
		}
		written := until(func() bool { b, err := os.ReadFile(marker); return err == nil && string(b) == version })
		release := func() {}
		if written {
			release = i.hold(marker)
		} else {
			i.t.Error("the setup did not write its marker")
		}
		defer release()
		releaseProgram()
		if !moment {
			<-ended
		} else if until(func() bool {
			left, err := os.ReadDir(filepath.Join(i.dir, "new"))
			return err == nil && len(left) == 0
		}) {
			time.Sleep(2 * time.Second)
		}
	}()
	code, log := i.silent(setup)
	close(ended)
	<-released
	return code, log
}

// hold opens path so that others can read and write it but not delete or
// replace it, until release.
func (i *install) hold(path string) (release func()) {
	p, err := windows.UTF16PtrFromString(path)
	var h windows.Handle
	if err == nil {
		h, err = windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	}
	if err != nil {
		i.t.Errorf("cannot hold %s: %v", path, err)
		return func() {}
	}
	return func() { _ = windows.CloseHandle(h) }
}

// processes lists the running programs of the install folder: name, then PIDs.
func (i *install) processes() map[string][]uint32 {
	found := map[string][]uint32{}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		i.t.Fatal(err)
	}
	defer windows.CloseHandle(snapshot)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &e); err == nil; err = windows.Process32Next(snapshot, &e) {
		p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		var buf [1024]uint16
		n := uint32(len(buf))
		err = windows.QueryFullProcessImageName(p, 0, &buf[0], &n)
		_ = windows.CloseHandle(p)
		if path := windows.UTF16ToString(buf[:n]); err == nil && strings.EqualFold(filepath.Dir(path), i.dir) {
			name := strings.ToLower(filepath.Base(path))
			found[name] = append(found[name], e.ProcessID)
		}
	}
	return found
}

// appPID is the PID of the one running app, 0 if there is none or more.
func (i *install) appPID() uint32 {
	if p := i.processes()["cloudferry-app.exe"]; len(p) == 1 {
		return p[0]
	}
	return 0
}

func (i *install) daemonPID() int {
	h, err := i.client.Health()
	if err != nil {
		return 0
	}
	return h.PID
}

// hashes of the installed files; "" for one that is missing.
func (i *install) hashes() map[string]string {
	out := map[string]string{}
	for _, name := range programFiles {
		b, err := os.ReadFile(filepath.Join(i.dir, name))
		if err != nil {
			out[name] = ""
			continue
		}
		out[name] = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	return out
}

// fileVersion is what File Explorer shows as the product version of a program.
func fileVersion(t *testing.T, path string) string {
	t.Helper()
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil {
		t.Errorf("%s has no version: %v", path, err)
		return ""
	}
	block := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&block[0])); err != nil {
		t.Fatal(err)
	}
	var translation *[2]uint16
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&block[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&translation), &n); err != nil {
		t.Fatal(err)
	}
	var value *uint16
	key := fmt.Sprintf(`\StringFileInfo\%04x%04x\ProductVersion`, translation[0], translation[1])
	if err := windows.VerQueryValue(unsafe.Pointer(&block[0]), key, unsafe.Pointer(&value), &n); err != nil {
		t.Fatal(err)
	}
	return windows.UTF16PtrToString(value)
}

// checkVersions: the three programs and the uninstall entry are of one version.
func (i *install) checkVersions(version string) {
	i.t.Helper()
	if out := i.cli("version"); strings.TrimSpace(out) != "cloudferry v"+version {
		i.t.Errorf("cloudferry version = %q, want %s", out, version)
	}
	for _, name := range []string{"cloudferry-app.exe", "cloudferry.exe"} {
		if got := fileVersion(i.t, filepath.Join(i.dir, name)); got != version {
			i.t.Errorf("%s says version %q, want %q", name, got, version)
		}
	}
	want := "rclone v" + os.Getenv("CF_RCLONE_PIN")
	if out, _ := i.run(filepath.Join(i.dir, "rclone.exe"), "version"); !strings.HasPrefix(out, want) {
		i.t.Errorf("rclone version = %.40q, want %s", out, want)
	}
	if got := registryString(appID, "DisplayVersion"); got != version {
		i.t.Errorf("uninstall entry says %q, want %q", got, version)
	}
}

func registryString(key, name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

func registryHas(key string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	_ = k.Close()
	return true
}

func (i *install) runEntry() string { return registryString(runKeyPath, "CloudFerry") }

func (i *install) wantRunEntry() string {
	return `"` + filepath.Join(i.dir, "cloudferry-app.exe") + `" --background`
}

func (i *install) appLog() string {
	b, _ := os.ReadFile(filepath.Join(i.local, "CloudFerry", "state", "app.log"))
	return string(b)
}

// logged waits for a line that the app writes after the first from bytes.
func (i *install) logged(from int, text string) {
	i.t.Helper()
	eventually(i.t, 3*time.Minute, "the app to log "+text, func() bool {
		s := i.appLog()
		return len(s) > from && strings.Contains(s[from:], text)
	})
}

func setupRuns() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr("CloudFerry-setup"))
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(h)
	return true
}

func hasWindow(pid uint32) bool {
	return slices.ContainsFunc(ofProcess(int(pid)), func(w window) bool { return w.title == "CloudFerry" })
}

// releases is GitHub for the old app: one release, the new installer.
type releases struct {
	version string
	setup   []byte

	mu     sync.Mutex
	badSum bool
}

func (r *releases) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	name := "CloudFerry-Setup-" + r.version + ".exe"
	base := "/ArkanArsalan/CloudFerry/releases/download/v" + r.version + "/"
	switch req.URL.Path {
	case "/repos/ArkanArsalan/CloudFerry/releases":
		asset := func(n string, size int) map[string]any {
			return map[string]any{"name": n, "size": size, "state": "uploaded", "browser_download_url": "https://github.com" + base + n}
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"tag_name": "v" + r.version, "prerelease": strings.Contains(r.version, "-"),
			"assets": []any{asset(name, len(r.setup)), asset("SHA256SUMS", 100)}}})
	case base + "SHA256SUMS":
		sum := sha256.Sum256(r.setup)
		r.mu.Lock()
		if r.badSum {
			sum[0]++
		}
		r.mu.Unlock()
		fmt.Fprintf(w, "%x  %s\n", sum, name)
	case base + name:
		_, _ = w.Write(r.setup)
	default:
		http.NotFound(w, req)
	}
}

func TestInstall(t *testing.T) {
	oldSetup, newSetup, newVersion := os.Getenv("CF_SETUP_OLD"), os.Getenv("CF_SETUP_NEW"), os.Getenv("CF_NEW_VERSION")
	if os.Getenv("GITHUB_ACTIONS") != "true" || oldSetup == "" || newSetup == "" || newVersion == "" || os.Getenv("CF_RCLONE_PIN") == "" {
		t.Fatal("this test installs for the user who runs it: only CI does, with CF_SETUP_OLD, CF_SETUP_NEW, CF_NEW_VERSION and CF_RCLONE_PIN")
	}
	root := `C:\cf test`
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "Jörg Müller")
	local, roaming := redirectFolders(t, profile)
	i := &install{
		t: t, local: local, roaming: roaming, newVersion: newVersion,
		dir:       filepath.Join(local, "Programs", "CloudFerry"),
		logs:      filepath.Join(root, "logs"),
		startMenu: filepath.Join(roaming, "Microsoft", "Windows", "Start Menu", "Programs", "CloudFerry.lnk"),
		client:    &api.Client{SocketPath: api.SocketPath(filepath.Join(local, "CloudFerry", "run"))},
	}
	synced, cloud := filepath.Join(profile, "Cloud Docs"), filepath.Join(root, "cloud")
	for _, d := range []string{i.logs, synced, filepath.Join(cloud, "C")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(i.dir, "cloudferry.exe")); err == nil {
			_, _ = i.run(filepath.Join(i.dir, "cloudferry.exe"), "service", "stop")
		}
		for _, pid := range i.processes()["cloudferry-app.exe"] {
			if p, err := os.FindProcess(int(pid)); err == nil {
				_ = p.Kill() // only at the end of the test
			}
		}
		if t.Failed() {
			for _, dir := range []string{filepath.Join(local, "CloudFerry", "state"), i.logs, filepath.Join(local, "Temp")} {
				_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
					if err == nil && !d.IsDir() && strings.HasSuffix(strings.ToLower(path), ".log") || strings.HasSuffix(path, ".txt") && err == nil && strings.Contains(path, "Setup Log") {
						b, _ := os.ReadFile(path)
						t.Logf("%s:\n%s", path, b)
					}
					return nil
				})
			}
		}
	})

	// The update server and the trigger of the old app.
	setup, err := os.ReadFile(newSetup)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("installer: %s, %.1f MB", filepath.Base(newSetup), float64(len(setup))/(1<<20))
	server := &releases{version: newVersion, setup: setup}
	web := httptest.NewServer(server)
	t.Cleanup(web.Close)
	trigger := filepath.Join(root, "press-update")
	t.Setenv("CF_INSTALLTEST_SERVER", web.Listener.Addr().String())
	t.Setenv("CF_INSTALLTEST_TRIGGER", trigger)
	pressUpdate := func() {
		if err := os.WriteFile(trigger, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Log("== a silent new install")
	if code, log := i.silent(oldSetup); code != 0 {
		t.Fatalf("install: exit %d\n%s", code, log)
	}
	for name, hash := range i.hashes() {
		if hash == "" {
			t.Fatalf("%s is not in %s", name, i.dir)
		}
	}
	i.checkVersions(oldVersion)
	if got := i.runEntry(); got != i.wantRunEntry() {
		t.Errorf("start at sign-in of a new install: Run = %q", got)
	}
	if _, err := os.Stat(i.startMenu); err != nil {
		t.Errorf("no Start menu entry: %v", err)
	}
	for _, left := range []string{"new", "old", "update.pending"} {
		if _, err := os.Stat(filepath.Join(i.dir, left)); err == nil {
			t.Errorf("%s is left in the install folder", left)
		}
	}
	if p := i.processes(); len(p) != 0 {
		t.Errorf("a silent new install started %v", p)
	}

	t.Log("== a synced folder, with the installed rclone")
	rc := filepath.Join(profile, "rc.conf")
	rclone := filepath.Join(i.dir, "rclone.exe")
	config := filepath.Join(local, "CloudFerry", "config", "config.toml")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(rc, fmt.Sprintf("[testremote]\ntype = alias\nremote = %s\n", cloud))
	write(config, fmt.Sprintf("[daemon]\nrclone_config = %q\nnotifications = false\n\n"+
		"[[pair]]\nname = \"docs\"\nlocal = %q\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"C\"\n", rc, synced))
	// SAFETY GUARD: the private config lists exactly testremote:.
	if out, code := i.run(rclone, "--config", rc, "listremotes"); code != 0 || strings.TrimSpace(out) != "testremote:" {
		t.Fatalf("SAFETY: listremotes = %q, %d", out, code)
	}
	for _, name := range []string{"one.txt", "two.txt", "three.txt", "four.txt", "five.txt", "gone.txt"} {
		write(filepath.Join(cloud, "C", name), name)
	}
	i.cli("link", "--yes", "docs")
	// Deleted in the cloud: the first sync of the daemon moves it to the trash.
	if err := os.Remove(filepath.Join(cloud, "C", "gone.txt")); err != nil {
		t.Fatal(err)
	}
	first := start(t, filepath.Join(i.dir, "cloudferry-app.exe"), "--background")
	eventually(t, 90*time.Second, "the daemon", func() bool { return i.daemonPID() != 0 })
	appPID := uint32(first.cmd.Process.Pid)
	write(filepath.Join(synced, "mine.txt"), "mine")
	there := func(path string) func() bool {
		return func() bool { _, err := os.Stat(path); return err == nil }
	}
	eventually(t, 3*time.Minute, "the file in the cloud", there(filepath.Join(cloud, "C", "mine.txt")))
	trashed := func() []string {
		var found []string
		_ = filepath.WalkDir(filepath.Join(local, "CloudFerry", "data", "trash"), func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Name() == "gone.txt" {
				found = append(found, path)
			}
			return nil
		})
		return found
	}
	eventually(t, 3*time.Minute, "the trash", func() bool { return len(trashed()) == 1 })
	kept := map[string]string{filepath.Join(synced, "mine.txt"): "mine", filepath.Join(synced, "one.txt"): "one.txt", trashed()[0]: "gone.txt", rc: "", config: ""}
	for path := range kept {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		kept[path] = string(b)
	}
	checkKept := func() {
		t.Helper()
		for path, want := range kept {
			if b, err := os.ReadFile(path); err != nil || string(b) != want {
				t.Errorf("%s: %q, %v", path, b, err)
			}
		}
	}
	eventually(t, time.Minute, "the Explorer menu", func() bool { return registryHas(menuKey) })

	t.Log("== start at sign-in switched off, as the switch of the app does")
	if _, err := i.client.SetStartup(false); err != nil {
		t.Fatal(err)
	}
	if got := i.runEntry(); got != "" {
		t.Fatalf("Run = %q after switching off", got)
	}

	// unchanged: an update that must not install anything, or that failed.
	before := i.hashes()
	unchanged := func() {
		t.Helper()
		if got := i.hashes(); !maps.Equal(got, before) {
			t.Errorf("the programs changed: %v, were %v", got, before)
		}
		i.checkVersions(oldVersion)
		checkKept()
	}

	t.Log("== Update with a wrong checksum")
	server.mu.Lock()
	server.badSum = true
	server.mu.Unlock()
	daemon := i.daemonPID()
	seen := len(i.appLog())
	pressUpdate()
	i.logged(seen, "The download is damaged.")
	time.Sleep(5 * time.Second)
	unchanged()
	if i.appPID() != appPID || i.daemonPID() != daemon || setupRuns() {
		t.Errorf("app %d (was %d), daemon %d (was %d), setup runs %v", i.appPID(), appPID, i.daemonPID(), daemon, setupRuns())
	}
	server.mu.Lock()
	server.badSum = false
	server.mu.Unlock()

	t.Log("== Update that fails: the app's file cannot be replaced")
	// Held so that it can be read and run, and neither renamed over nor removed.
	// The app is replaced last: all other files are put back.
	held, err := windows.CreateFile(windows.StringToUTF16Ptr(filepath.Join(i.dir, "cloudferry-app.exe")),
		windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen = len(i.appLog())
	pressUpdate()
	i.logged(seen, "The new version was not installed.")
	eventually(t, time.Minute, "the setup to end", func() bool { return !setupRuns() })
	_ = windows.CloseHandle(held)
	eventually(t, time.Minute, "the app to be back", func() bool { p := i.appPID(); return p != 0 && p != appPID })
	appPID = i.appPID()
	eventually(t, time.Minute, "its window", func() bool { return hasWindow(appPID) })
	eventually(t, 90*time.Second, "the daemon to be back", func() bool { return i.daemonPID() != 0 })
	if shot := os.Getenv("CF_APP_SHOT"); shot != "" {
		time.Sleep(8 * time.Second) // for the page to draw
		screenshot(t, shot)
	}
	unchanged()
	// It failed where it was meant to, after the other files had been replaced.
	var setupLogs string
	found, _ := filepath.Glob(filepath.Join(local, "Temp", "Setup Log*.txt"))
	for _, path := range found {
		b, _ := os.ReadFile(path)
		setupLogs += string(b)
	}
	if !strings.Contains(setupLogs, "cannot replace cloudferry-app.exe") {
		t.Errorf("the setup did not fail at the app's file:\n%s", setupLogs)
	}
	if got := i.runEntry(); got != "" {
		t.Errorf("a failed update wrote Run = %q", got)
	}
	for _, left := range []string{"new", "old", "update.pending"} {
		if _, err := os.Stat(filepath.Join(i.dir, left)); err == nil {
			t.Errorf("%s is left after a failed update", left)
		}
	}

	t.Log("== Update")
	daemon = i.daemonPID()
	seen = len(i.appLog())
	pressUpdate()
	eventually(t, 5*time.Minute, "the new version", func() bool {
		out, err := exec.Command(filepath.Join(i.dir, "cloudferry.exe"), "version").Output()
		return err == nil && strings.TrimSpace(string(out)) == "cloudferry v"+newVersion
	})
	eventually(t, 2*time.Minute, "the setup to end", func() bool { return !setupRuns() })
	eventually(t, time.Minute, "the new app", func() bool { p := i.appPID(); return p != 0 && p != appPID })
	appPID = i.appPID()
	eventually(t, time.Minute, "its window", func() bool { return hasWindow(appPID) })
	eventually(t, 90*time.Second, "the new daemon", func() bool { p := i.daemonPID(); return p != 0 && p != daemon })
	i.checkVersions(newVersion)
	checkKept()
	if got := i.runEntry(); got != "" {
		t.Errorf("the update switched start at sign-in on: Run = %q", got)
	}
	if s := i.appLog()[seen:]; strings.Contains(s, "was not installed") {
		t.Errorf("the new app says:\n%s", s)
	}
	eventually(t, 2*time.Minute, "the download to be removed", func() bool {
		left, _ := filepath.Glob(filepath.Join(local, "cloudferry-app", "update", "*"))
		return len(left) == 0
	})

	t.Log("== the older installer over the newer version")
	daemon = i.daemonPID()
	before = i.hashes()
	code, log := i.silent(oldSetup)
	if code == 0 || !strings.Contains(log, "A newer version of CloudFerry") {
		t.Errorf("downgrade: exit %d\n%s", code, log)
	}
	if !maps.Equal(i.hashes(), before) || i.appPID() != appPID || i.daemonPID() != daemon {
		t.Errorf("a refused downgrade changed something: app %d (was %d), daemon %d (was %d)", i.appPID(), appPID, i.daemonPID(), daemon)
	}
	i.checkVersions(newVersion)

	t.Log("== the installer over the running copy")
	if code, log := i.silent(newSetup); code != 0 {
		t.Fatalf("install over: exit %d\n%s", code, log)
	}
	eventually(t, time.Minute, "the app again", func() bool { p := i.appPID(); return p != 0 && p != appPID })
	appPID = i.appPID()
	eventually(t, 90*time.Second, "the daemon again", func() bool { p := i.daemonPID(); return p != 0 && p != daemon })
	time.Sleep(5 * time.Second)
	if hasWindow(appPID) {
		t.Error("an app that was started again in the background shows its window")
	}
	if got := i.runEntry(); got != "" {
		t.Errorf("the install over it switched start at sign-in on: Run = %q", got)
	}
	checkKept()

	// appAndDaemon waits for a running app and its daemon.
	appAndDaemon := func() {
		t.Helper()
		eventually(t, time.Minute, "one app", func() bool { appPID = i.appPID(); return appPID != 0 })
		eventually(t, 90*time.Second, "the daemon", func() bool { return i.daemonPID() != 0 })
	}

	t.Log("== a replacement that was cut off, then the setup again")
	good := i.hashes()
	i.run(filepath.Join(i.dir, "cloudferry-app.exe"), "--quit")
	eventually(t, time.Minute, "the app to end", func() bool { return len(i.processes()["cloudferry-app.exe"]) == 0 })
	i.cli("service", "stop")
	// As after a power cut: the marker, a file that still waits, old files.
	// cloudferry.exe and the app stay whole, as every rename is one step.
	for _, name := range []string{"rclone.exe", "LICENSE.txt"} {
		write(filepath.Join(i.dir, name), "the old "+name)
	}
	if err := os.MkdirAll(filepath.Join(i.dir, "new"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(i.dir, "new", "cloudferry.exe"), "waits")
	write(filepath.Join(i.dir, "update.pending"), newVersion)
	for _, args := range [][]string{{"run"}, {"sync", "docs"}, {"link", "--yes", "docs"}} {
		limit, done := context.WithTimeout(context.Background(), 30*time.Second) // a daemon that starts is killed
		cmd := exec.CommandContext(limit, filepath.Join(i.dir, "cloudferry.exe"), args...)
		cmd.WaitDelay = 5 * time.Second
		if out, err := cmd.CombinedOutput(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "was interrupted") {
			t.Errorf("cloudferry %q: %v: %s", args, err, out)
		}
		done()
	}
	seen = len(i.appLog())
	start(t, filepath.Join(i.dir, "cloudferry-app.exe"), "--background")
	i.logged(seen, "was interrupted")
	time.Sleep(10 * time.Second)
	appPID = i.appPID()
	if p := i.processes(); appPID == 0 || len(p["cloudferry.exe"]) != 0 || i.daemonPID() != 0 {
		t.Errorf("cut off: %v, daemon %d; want the app and no daemon", p, i.daemonPID())
	}
	// With the message of the app still open. A program that holds the marker for
	// good: the setup ends, says so in its log, and nothing syncs.
	marker := filepath.Join(i.dir, "update.pending")
	code, log = i.heldSetup(newSetup, newVersion, false)
	if _, err := os.Stat(marker); code != 0 || err != nil || !strings.Contains(log, "cannot delete update.pending") {
		t.Fatalf("the setup while the marker is held: exit %d, marker %v\n%s", code, err, log)
	}
	// One that holds it for a moment: the setup tries again and removes it.
	if code, log := i.heldSetup(newSetup, newVersion, true); code != 0 {
		t.Fatalf("the setup again: exit %d\n%s", code, log)
	}
	if got := i.hashes(); !maps.Equal(got, good) {
		t.Errorf("after the setup again: %v, want %v", got, good)
	}
	for _, left := range []string{"new", "old", "update.pending"} {
		if _, err := os.Stat(filepath.Join(i.dir, left)); err == nil {
			t.Errorf("%s is left after the setup ran again", left)
		}
	}
	eventually(t, time.Minute, "the app again", func() bool { p := i.appPID(); return p != 0 && p != appPID })
	appPID = i.appPID()
	eventually(t, 90*time.Second, "the daemon again", func() bool { return i.daemonPID() != 0 })
	checkKept()

	t.Log("== the installer while the app does not close")
	before, daemon = i.hashes(), i.daemonPID()
	// The app's lock stays when the app has gone, as with an app that hangs.
	lock, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr("wails-app-io.github.arkanarsalan.cloudferry.app-sim"))
	if lock == 0 {
		t.Fatal(err)
	}
	code, log = i.silent(newSetup)
	// The app that the setup starts again must still find the lock, and end.
	time.Sleep(5 * time.Second)
	_ = windows.CloseHandle(lock)
	if code == 0 || !strings.Contains(log, "CloudFerry is still open, so nothing was changed.") {
		t.Errorf("install while the app is open: exit %d\n%s", code, log)
	}
	if !maps.Equal(i.hashes(), before) || i.daemonPID() != daemon {
		t.Errorf("something changed: daemon %d (was %d)", i.daemonPID(), daemon)
	}
	i.checkVersions(newVersion)

	// holdDaemon stands in for a daemon that cannot be stopped: the daemon's
	// lock (cmd/cloudferry) with the PID of this test, which has no stop event.
	holdDaemon := func() (release func()) {
		t.Helper()
		i.cli("service", "stop")
		f, err := os.OpenFile(filepath.Join(local, "CloudFerry", "run", "+daemon.lock"), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(0); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(f, "%d run", os.Getpid()); err != nil {
			t.Fatal(err)
		}
		at := &windows.Overlapped{Offset: 1 << 30}
		if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, at); err != nil {
			t.Fatal(err)
		}
		return func() {
			_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, at)
			_ = f.Truncate(0)
			_ = f.Close()
		}
	}
	start(t, filepath.Join(i.dir, "cloudferry-app.exe"), "--background")
	appAndDaemon()
	if _, err := i.client.SetStartup(true); err != nil {
		t.Fatal(err)
	}

	t.Log("== the installer while the background program does not stop")
	release := holdDaemon()
	before = i.hashes()
	appPID = i.appPID()
	code, log = i.silent(newSetup)
	if code == 0 || !strings.Contains(log, "background program did not stop, so nothing was changed.") {
		t.Errorf("install while the daemon does not stop: exit %d\n%s", code, log)
	}
	if !maps.Equal(i.hashes(), before) {
		t.Error("the programs changed")
	}
	// The app that the setup closed is back.
	eventually(t, time.Minute, "the app again", func() bool { p := i.appPID(); return p != 0 && p != appPID })

	t.Log("== uninstall while the background program does not stop")
	appPID = i.appPID()
	_, log = i.silent(filepath.Join(i.dir, "unins000.exe"))
	uninstallLog := filepath.Join(i.logs, fmt.Sprintf("%d-unins000.exe.log", i.setups))
	eventually(t, 2*time.Minute, "the refusal", func() bool {
		b, _ := os.ReadFile(uninstallLog)
		return strings.Contains(string(b), "did not stop, so nothing was removed.")
	})
	time.Sleep(5 * time.Second)
	if !maps.Equal(i.hashes(), before) || !registryHas(appID) || i.runEntry() != i.wantRunEntry() || !registryHas(menuKey) {
		t.Errorf("a refused uninstall removed something: entry %v, Run %q, menu %v", registryHas(appID), i.runEntry(), registryHas(menuKey))
	}
	// The app that the uninstaller closed is back.
	eventually(t, time.Minute, "the app after the refusal", func() bool { p := i.appPID(); return p != 0 && p != appPID })
	release()
	checkKept()
	appAndDaemon()

	uninstall := func() {
		t.Helper()
		code, log := i.silent(filepath.Join(i.dir, "unins000.exe"))
		if code != 0 {
			t.Fatalf("uninstall: exit %d\n%s", code, log)
		}
		// The uninstaller goes on in a copy of itself.
		eventually(t, 2*time.Minute, "the uninstall", func() bool {
			_, err := os.Stat(i.dir)
			return !registryHas(appID) && os.IsNotExist(err)
		})
	}

	t.Log("== uninstall")
	if got := i.runEntry(); got != i.wantRunEntry() || !registryHas(menuKey) {
		t.Fatalf("before the uninstall: Run = %q, menu %v", got, registryHas(menuKey))
	}
	uninstall()
	if p := i.processes(); len(p) != 0 || i.daemonPID() != 0 {
		t.Errorf("still running after the uninstall: %v, daemon %d", p, i.daemonPID())
	}
	if got := i.runEntry(); got != "" {
		t.Errorf("Run = %q after the uninstall", got)
	}
	for _, key := range []string{menuKey, `Software\Classes\*\shell\CloudFerry`} {
		if registryHas(key) {
			t.Errorf("%s is left", key)
		}
	}
	if _, err := os.Stat(i.startMenu); err == nil {
		t.Error("the Start menu entry is left")
	}
	checkKept()

	t.Log("== a new install after an uninstall")
	if code, log := i.silent(newSetup); code != 0 {
		t.Fatalf("install again: exit %d\n%s", code, log)
	}
	if got := i.runEntry(); got != i.wantRunEntry() {
		t.Errorf("start at sign-in of a new install after an uninstall: Run = %q", got)
	}
	// A browser that the app started can sit in the install folder: the files go,
	// the empty folder may stay until the next sign-in.
	holder := exec.Command("ping", "-n", "300", "127.0.0.1")
	holder.Dir = i.dir
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Process.Kill(); _ = holder.Wait() }()
	// And one file that cannot be deleted is logged.
	locked, err := windows.CreateFile(windows.StringToUTF16Ptr(filepath.Join(i.dir, "LICENSE.txt")),
		windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(locked) }()
	if code, log := i.silent(filepath.Join(i.dir, "unins000.exe")); code != 0 {
		t.Fatalf("uninstall with the folder in use: exit %d\n%s", code, log)
	}
	uninstallLog = filepath.Join(i.logs, fmt.Sprintf("%d-unins000.exe.log", i.setups))
	eventually(t, 2*time.Minute, "the files to go", func() bool {
		left, err := os.ReadDir(i.dir)
		return !registryHas(appID) && err == nil && len(left) == 1 && left[0].Name() == "LICENSE.txt"
	})
	if b, _ := os.ReadFile(uninstallLog); !strings.Contains(string(b), "cannot delete ") {
		t.Errorf("the file that stays is not in the log:\n%s", b)
	}
	checkKept()
}
