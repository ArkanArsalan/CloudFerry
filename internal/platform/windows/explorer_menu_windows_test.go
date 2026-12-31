//go:build windows && explorer

package windows

// The right-click menu as File Explorer builds it, read through the shell's own
// IContextMenu. Only for the CI-only tests (build tag "explorer"): they write
// to the real classes of the current user.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

var (
	menuShell32 = windows.NewLazySystemDLL("shell32.dll")
	menuUser32  = windows.NewLazySystemDLL("user32.dll")

	procSHParseDisplayName = shell32.NewProc("SHParseDisplayName")
	procSHBindToParent     = shell32.NewProc("SHBindToParent")
	procSHGetDesktopFolder = shell32.NewProc("SHGetDesktopFolder")
	procCreatePopupMenu    = menuUser32.NewProc("CreatePopupMenu")
	procDestroyMenu        = menuUser32.NewProc("DestroyMenu")
	procGetMenuItemCount   = menuUser32.NewProc("GetMenuItemCount")
	procGetMenuString      = menuUser32.NewProc("GetMenuStringW")
	procGetSubMenu         = menuUser32.NewProc("GetSubMenu")
	procGetMenuItemID      = menuUser32.NewProc("GetMenuItemID")

	iidShellFolder  = windows.GUID{Data1: 0x000214E6, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidContextMenu  = windows.GUID{Data1: 0x000214E4, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidContextMenu2 = windows.GUID{Data1: 0x000214F4, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

const firstID = 1

type comObject struct{ vtbl *[32]uintptr }

// call runs method n of the object's table and fails the test on an error.
// The pointers in args must not move when the stack grows on the way down.
//
//go:uintptrescapes
func (o *comObject) call(t *testing.T, n int, args ...uintptr) {
	t.Helper()
	hr, _, _ := syscall.SyscallN(o.vtbl[n], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		t.Fatalf("COM method %d: %#x", n, uint32(hr))
	}
}

func (o *comObject) release() {
	syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
}

// comThread keeps the test on one thread with COM set up.
func comThread(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CoUninitialize(); runtime.UnlockOSThread() })
}

func pidlOf(t *testing.T, path string) unsafe.Pointer {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	var pidl unsafe.Pointer
	hr, _, _ := procSHParseDisplayName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0)
	if int32(hr) < 0 {
		t.Fatalf("SHParseDisplayName(%q): %#x", path, uint32(hr))
	}
	t.Cleanup(func() { windows.CoTaskMemFree(pidl) })
	return pidl
}

// itemsMenu is the context menu of items of one folder, as for a selection.
func itemsMenu(t *testing.T, paths ...string) *comObject {
	t.Helper()
	var folder *comObject
	var children []unsafe.Pointer
	for _, p := range paths {
		var f *comObject
		var child unsafe.Pointer
		hr, _, _ := procSHBindToParent.Call(uintptr(pidlOf(t, p)), uintptr(unsafe.Pointer(&iidShellFolder)),
			uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&child)))
		if int32(hr) < 0 {
			t.Fatalf("SHBindToParent(%q): %#x", p, uint32(hr))
		}
		if folder == nil {
			folder = f
		} else {
			f.release()
		}
		children = append(children, child)
	}
	defer folder.release()
	var menu *comObject
	t.Cleanup(func() {
		if menu != nil {
			menu.release()
		}
	})
	// GetUIObjectOf
	folder.call(t, 10, 0, uintptr(len(children)), uintptr(unsafe.Pointer(&children[0])),
		uintptr(unsafe.Pointer(&iidContextMenu)), 0, uintptr(unsafe.Pointer(&menu)))
	return menu
}

// backgroundMenu is the context menu of the empty space in a folder.
func backgroundMenu(t *testing.T, dir string) *comObject {
	t.Helper()
	var desktop, folder, menu *comObject
	hr, _, _ := procSHGetDesktopFolder.Call(uintptr(unsafe.Pointer(&desktop)))
	if int32(hr) < 0 {
		t.Fatalf("SHGetDesktopFolder: %#x", uint32(hr))
	}
	defer desktop.release()
	// BindToObject, then CreateViewObject
	desktop.call(t, 5, uintptr(pidlOf(t, dir)), 0, uintptr(unsafe.Pointer(&iidShellFolder)), uintptr(unsafe.Pointer(&folder)))
	defer folder.release()
	folder.call(t, 8, 0, uintptr(unsafe.Pointer(&iidContextMenu)), uintptr(unsafe.Pointer(&menu)))
	t.Cleanup(menu.release)
	return menu
}

type entry struct {
	text string
	id   uintptr
	sub  []entry
}

// read builds the menu and returns its entries, submenus filled as when opened.
func read(t *testing.T, cm *comObject) []entry {
	t.Helper()
	menu, _, _ := procCreatePopupMenu.Call()
	t.Cleanup(func() { procDestroyMenu.Call(menu) })
	const cmfNormal, cmfExplore = 0, 4
	cm.call(t, 3, menu, 0, firstID, 0x7FFF, cmfNormal|cmfExplore) // QueryContextMenu
	var cm2 *comObject
	cm.call(t, 0, uintptr(unsafe.Pointer(&iidContextMenu2)), uintptr(unsafe.Pointer(&cm2)))
	t.Cleanup(cm2.release)
	return entries(cm2, menu)
}

func entries(cm2 *comObject, menu uintptr) []entry {
	n, _, _ := procGetMenuItemCount.Call(menu)
	var out []entry
	for i := uintptr(0); i < n; i++ {
		var buf [512]uint16
		const byPosition = 0x400
		procGetMenuString.Call(menu, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), byPosition)
		e := entry{text: strings.ReplaceAll(windows.UTF16ToString(buf[:]), "&&", "\x00")}
		e.text = strings.ReplaceAll(strings.ReplaceAll(e.text, "&", ""), "\x00", "&")
		e.id, _, _ = procGetMenuItemID.Call(menu, i)
		if sub, _, _ := procGetSubMenu.Call(menu, i); sub != 0 {
			const wmInitMenuPopup = 0x117
			syscall.SyscallN(cm2.vtbl[6], uintptr(unsafe.Pointer(cm2)), wmInitMenuPopup, sub, i) // HandleMenuMsg
			e.sub = entries(cm2, sub)
		}
		out = append(out, e)
	}
	return out
}

// invoke chooses the entry with this menu id. dir is the folder the window
// shows, which File Explorer hands over with the choice.
func invoke(t *testing.T, cm *comObject, id uintptr, dir string) {
	t.Helper()
	wide, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	// CMINVOKECOMMANDINFOEX
	info := struct {
		size, mask                      uint32
		hwnd, verb                      uintptr
		parameters, dir                 *byte
		show                            int32
		hotKey                          uint32
		icon                            uintptr
		title                           *byte
		verbW                           uintptr
		parametersW, directoryW, titleW *uint16
		x, y                            int32
	}{verb: id - firstID, verbW: id - firstID, show: 1, directoryW: wide}
	info.size = uint32(unsafe.Sizeof(info))
	const seeMaskNoAsync, cmicUnicode = 0x100, 0x4000
	info.mask = seeMaskNoAsync | cmicUnicode
	cm.call(t, 4, uintptr(unsafe.Pointer(&info))) // InvokeCommand
}

// menuArgsEnv names the file in which the stand-in for the app writes the
// arguments Explorer started it with.
const menuArgsEnv = "CF_MENU_ARGS"

// The test program also stands in for cloudferry-app.exe.
func TestMain(m *testing.M) {
	if out := os.Getenv(menuArgsEnv); out != "" && len(os.Args) > 1 && os.Args[1] == "--action" {
		cwd, err := os.Getwd()
		if err != nil {
			os.Exit(1)
		}
		if err := os.WriteFile(out+".part", []byte(strings.Join(append(os.Args[1:], cwd), "\n")), 0o600); err != nil {
			os.Exit(1)
		}
		if err := os.Rename(out+".part", out); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// ours is the entries of the CloudFerry submenu in the menu, nil without one.
func ours(entries []entry) []entry {
	for _, e := range entries {
		if e.text == "CloudFerry" {
			return e.sub
		}
	}
	return nil
}

func texts(entries []entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.text)
	}
	return out
}

// realClassesEnv is set by CI only: the test below writes to the classes of the
// user who runs it.
const realClassesEnv = "CF_EXPLORER_REAL_CLASSES"

// What File Explorer shows for the keys that Sync writes, and what it starts.
// It writes to the real classes of the current user.
func TestExplorerMenuAsExplorerShowsIt(t *testing.T) {
	if os.Getenv(realClassesEnv) != "1" {
		t.Fatalf("this test writes to the real registry classes of this user; only CI, which sets %s, may run it", realClassesEnv)
	}
	comThread(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	// t.TempDir is a short name on CI (RUNNER~1). The folders are given to the
	// menu like that, which the condition has to get over.
	short := t.TempDir()
	root := longName(short)
	install := filepath.Join(root, "Jörg Müller", "CloudFerry")
	synced := filepath.Join(root, "Cloud of Jörg & %TEMP% ^(x) 'q' 日本")
	other, home := filepath.Join(root, "other"), filepath.Join(root, "home")
	off := filepath.Join(synced, "off")
	file := func(dir, name string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	odd := "100% of A & B ^ 'x' =,;! ü.txt"
	inside, deep := file(synced, odd), file(filepath.Join(synced, "sub dir"), "f.txt")
	second := file(synced, "second.txt")
	switchedOff, outside := file(off, "f.txt"), file(other, "f.txt")
	beside := file(synced+" 2", "f.txt") // its name starts like the synced folder
	homeFile, homeDir := file(home, "top.txt"), filepath.Dir(file(filepath.Join(home, "private"), "f.txt"))
	app := filepath.Join(install, appExe)
	if err := os.MkdirAll(install, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app, program, 0o700); err != nil {
		t.Fatal(err)
	}

	e := &Explorer{Classes: classesKey, Service: &Service{Root: registry.CURRENT_USER, InstallDir: install,
		Self: func() (string, error) { return app, nil }}}
	for _, class := range menuClasses {
		if _, exists, err := e.read(e.path(class)); err != nil || exists {
			t.Fatalf("there is a menu already (%v, %v): not touching it", exists, err)
		}
	}
	t.Cleanup(func() {
		if _, _, err := e.Uninstall(platform.FileManagerExt{}); err != nil {
			t.Error(err)
		}
	})
	// As many folders as a full home folder may have, the used ones among them.
	given := func(p string) string { return short + strings.TrimPrefix(p, root) }
	folders := []platform.SyncedFolder{{Path: given(synced), Except: []string{given(off)}}, {Path: given(home), FilesOnly: true}}
	for i := range 60 {
		folders = append(folders, platform.SyncedFolder{Path: filepath.Join(root, fmt.Sprintf("folder %02d", i))})
	}
	if _, err := e.Sync(folders); err != nil {
		t.Fatal(err)
	}

	all := []string{"Sync now", "Show conflict versions", "Open in cloud", "Pause or resume syncing"}
	for _, c := range []struct {
		what, path string
		shown      bool
	}{
		{"a file", inside, true},
		{"a file further in", deep, true},
		{"a file in capitals", strings.ToUpper(deep), true},
		{"the synced folder", synced, true},
		{"a folder inside", filepath.Dir(deep), true},
		{"a file of the home folder", homeFile, true},
		{"a folder of the home folder", homeDir, false},
		{"the home folder", home, false},
		{"a switched-off folder", off, false},
		{"a file in it", switchedOff, false},
		{"a file outside", outside, false},
		{"a folder outside", other, false},
		{"a file beside, in a folder of a longer name", beside, false},
	} {
		var want []string
		if c.shown {
			want = all
		}
		if got := texts(ours(read(t, itemsMenu(t, c.path)))); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", c.what, got, want)
		}
	}
	// One entry would start once per item: none with several.
	if got := ours(read(t, itemsMenu(t, inside, second))); got != nil {
		t.Errorf("two selected files: %q", texts(got))
	}
	for _, dir := range []string{synced, filepath.Dir(deep), other} {
		if got := ours(read(t, backgroundMenu(t, dir))); got != nil {
			t.Errorf("background of %s: %q", dir, texts(got))
		}
	}

	// What each entry starts.
	for _, path := range []string{inside, filepath.Dir(deep)} {
		for i, action := range []string{"sync", "conflicts", "web", "pause"} {
			out := filepath.Join(t.TempDir(), "args")
			t.Setenv(menuArgsEnv, out)
			cm := itemsMenu(t, path)
			items := ours(read(t, cm))
			if len(items) != len(all) {
				t.Fatalf("%s: %q", path, texts(items))
			}
			invoke(t, cm, items[i].id, filepath.Dir(path))
			got, cwd := started(t, out, action, path)
			want := strings.Join([]string{"--action", action, "--path", path}, "\n")
			if got != want {
				t.Errorf("%s: started with %q, want %q", action, got, want)
			}
			// The app has to leave this folder itself (app/os_windows.go).
			t.Logf("%s on %s: started in %q", action, path, cwd)
		}
	}
	// Whether NoWorkingDirectory changes that.
	k, err := registry.OpenKey(registry.CURRENT_USER, e.path("*")+`\shell\1sync`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetStringValue("NoWorkingDirectory", ""); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "args")
	t.Setenv(menuArgsEnv, out)
	cm := itemsMenu(t, inside)
	invoke(t, cm, ours(read(t, cm))[0].id, filepath.Dir(inside))
	_, cwd := started(t, out, "sync", inside)
	t.Logf("with NoWorkingDirectory: started in %q", cwd)

	// Uninstalled, nothing of it is left to see.
	if _, _, err := e.Uninstall(platform.FileManagerExt{}); err != nil {
		t.Fatal(err)
	}
	if got := ours(read(t, itemsMenu(t, inside))); got != nil {
		t.Errorf("after uninstall: %q", texts(got))
	}
}

// started waits for what the stand-in wrote: its arguments and its working
// directory.
func started(t *testing.T, out, action, path string) (args, cwd string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, err := os.ReadFile(out)
		if err == nil {
			i := strings.LastIndex(string(got), "\n")
			return string(got[:i]), string(got[i+1:])
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s on %s started nothing: %v", action, path, err)
		}
	}
}
